import {
AccountDetail,
AdminStatsResponse,
Item,
OperationResponse,
Order,
OrderBatchResponse,
OrderDTOResponse,
OrderDeliveredCard,
OrderOwnershipApproval,
OrderPriceAdjustResult,
OrderRefreshJobCancelResponse,
OrderRefreshResponse,
OrderReviewGiftResult,
OrderSingleRefreshResponse,
PaginatedResponse
} from './models';
import { contractClient,  runContractRequest } from '../../../shared/api-contract/client';
import { type RequestControlOptions } from '../../../shared/http/client';
import { collectionFrom, objectFrom } from '../../../shared/http/contract';
import { OrderRefreshStillRunningError } from './refreshErrors';
export type * from './models';

/** 订单刷新前端最多轮询约 90 秒，超过该预算必须请求取消后端 worker。 */
const orderRefreshPollLimit = 180;
/** 订单刷新取消和终态复查使用独立五秒网络预算，不能复用已超时或已 Abort 的主信号。 */
const orderRefreshCancelTimeoutMs = 5_000;

/** OrderListQuery 描述订单列表 operation 可传递的筛选和分页参数。 */
type OrderListQuery = {
  /** 账号筛选标识。 */ cookie_id?: string;
  /** 订单状态筛选值。 */ status?: string;
  /** 用户输入的文本搜索条件。 */ search?: string;
  /** 页码，从一开始。 */ page: number;
  /** 每页最大行数。 */ page_size: number;
};

/** OrderBatchTransportResponse 描述生成 operation 返回、尚未归一化状态枚举的批量订单结果。 */
type OrderBatchTransportResponse = {
  /** 批次是否包含失败项。 */ partial_failure: boolean;
  /** 可展示的批次执行说明。 */ message: string;
  /** 可选的输入订单总数。 */ total?: number;
  /** 已成功处理的订单数量。 */ success_count: number;
  /** 已失败处理的订单数量。 */ failed_count: number;
  /** 每个订单的 transport 结果。 */ results: Array<{
    /** 平台订单标识。 */ order_id?: string;
    /** 服务端返回的处理状态。 */ status?: string;
    /** 单项是否成功。 */ success?: boolean;
    /** 单项处理说明。 */ message: string;
    /** 所属账号标识。 */ cookie_id?: string;
    /** 不确定远端结果的补偿记录标识。 */ reconciliation_id?: string;
    /** 本地补偿警告。 */ reconciliation_warning?: string;
    /** 当前业务处理阶段。 */ stage?: string;
  }>;
};

/** 订单刷新轮询选项仅控制前端等待行为；不改变后端任务、HTTP 路径或请求体契约。 */
export interface OrderRefreshPollOptions extends RequestControlOptions {
  /** pollLimit 是本次前端最多读取任务状态的次数；省略时保持九十秒默认预算。 */
  pollLimit?: number;
  /** pollIntervalMs 是两次状态读取之间的等待毫秒数；默认五百毫秒。 */
  pollIntervalMs?: number;
}

/** 订单筛选器读取非敏感账号摘要。 */
export const getAccountDetails = async (options?: RequestControlOptions): Promise<AccountDetail[]> => {
  // response 是账号摘要 transport DTO 集合，转换后只向订单 UI 暴露非敏感字段。
  const response = await runContractRequest(/* signal 是本次订单账号摘要请求的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/accounts/details', { signal }), options);
  return response.map(/* item 是当前待转换的账号摘要 DTO。 */ item => ({
    id: item.id,
    enabled: item.enabled,
    auto_confirm: item.auto_confirm,
    remark: item.remark,
    pause_duration: item.pause_duration,
    paused_until: item.paused_until,
    paused: item.paused,
    username: item.username,
    show_browser: item.show_browser,
    nickname: item.nickname,
    avatar_url: item.avatar_url,
    profile_error: item.profile_error,
  }));
};

/** 订单关联商品展示读取当前商品索引。 */
export const getItems = async (accountID?: string, options?: RequestControlOptions): Promise<Item[]> => runContractRequest(/* signal 控制订单页商品读取的取消和超时。 */ signal => contractClient.GET('/api/v1/items', { params: { query: { cookie_id: accountID } }, signal }), options) as unknown as Promise<Item[]>;

/** 管理员统计仍由订单域兼容 API 提供给历史管理页面。 */
export const getAdminStats = async (): Promise<AdminStatsResponse> =>
  runContractRequest(/* signal 是本次管理员统计请求的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/admin/stats', { signal }));
// Orders
// normalizeOrderStatus 归一化订单状态。
const normalizeOrderStatus = (value: unknown): Order['status'] => {
  // status 状态值，用于当前 API 处理流程。
  const status = String(value || '');
  if (status === 'paid') return 'pending_ship';
  return ['processing', 'pending_ship', 'shipped', 'completed', 'cancelled', 'refunding'].includes(status)
    ? status as Order['status']
    : 'unknown';
};

// getOrders 读取订单列表。
export const getOrders = async (
  cookieId?: string,
  status?: string,
  page: number = 1,
  pageSize: number = 20,
  search?: string,
  options?: RequestControlOptions,
): Promise<PaginatedResponse<Order>> => {
  // params 请求参数，用于当前 API 处理流程。
  // params 是生成契约约束的订单筛选与分页查询参数。
  const params: OrderListQuery = { page, page_size: pageSize };
  if (cookieId) params.cookie_id = cookieId;
  if (status && status !== 'all') params.status = status;
  if (search?.trim()) params.search = search.trim();

  // response 是生成契约约束的订单分页 transport DTO。
  const response = await runContractRequest(/* signal 是本次订单分页请求的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/orders', {
    params: { query: params },
    signal,
  }), options);
  // legacyResponse 是保留给旧 handler 包装和测试夹具的适配视图，不扩散到 UI model。
  const legacyResponse = response as unknown;
  // pageResponse 是直接分页对象或 data/result 包装后的页面元数据。
  const pageResponse = objectFrom<Partial<PaginatedResponse<Order>> & { /** orders 是历史订单列表字段别名。 */ orders?: Order[] }>(legacyResponse, ['data', 'result']) || {};
  // rawOrders 是当前分页中的订单 transport DTO；兼容归一只在 adapter 内完成。
  const rawOrders = Array.isArray(pageResponse.orders) ? pageResponse.orders : collectionFrom<Order>(pageResponse.data, ['data', 'orders', 'items']);
  // orders 订单列表，用于当前 API 处理流程。
  const orders = rawOrders.map(/* item 是当前需要归一化状态与数量的订单 DTO。 */ item => ({
    ...item,
    id: item.order_id,
    order_status: normalizeOrderStatus(item.order_status),
    status: normalizeOrderStatus(item.status || item.order_status),
    quantity: Number(item.quantity || 1),
  }));
  return {
    success: true,
    data: orders,
    total: pageResponse.total || orders.length,
    page: pageResponse.page || page,
    page_size: pageResponse.page_size || pageSize,
    total_pages: pageResponse.total_pages || 1
  };
};

// getOrderDetail 读取订单详情。
export const getOrderDetail = async (orderId: string): Promise<{ /** success 表示是否成功。 */ success: boolean; /** data 表示数据。 */ data?: OrderDTOResponse }> => {
  // result 接口响应结果，用于当前 API 处理流程。
  const result = await runContractRequest(/* signal 是本次订单详情请求的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/orders/{order_id}', {
    params: { path: { order_id: orderId } },
    signal,
  }));
  // data 是将可选 transport 字段归一为 UI 模型稳定字符串/布尔值后的订单详情。
  const data: OrderDTOResponse = {
    ...result.data,
    spec_name: result.data.spec_name ?? '',
    spec_value: result.data.spec_value ?? '',
    is_bargain: result.data.is_bargain ?? 0,
    system_shipped: result.data.system_shipped ?? false,
    receiver_name: result.data.receiver_name ?? '',
    receiver_phone: result.data.receiver_phone ?? '',
    receiver_address: result.data.receiver_address ?? '',
    receiver_city: result.data.receiver_city ?? '',
    updated_at: result.data.updated_at ?? result.data.created_at,
  };
  return {
    success: true,
    data
  };
};

// updateOrder 更新订单。
export const updateOrder = async (orderId: string, data: Partial<Order>): Promise<OperationResponse> => {
  return runContractRequest(/* signal 是本次订单更新请求的超时与取消控制信号。 */ signal => contractClient.PUT('/api/v1/orders/{order_id}', {
    params: { path: { order_id: orderId } },
    body: data,
    signal,
  }));
};

// deleteOrder 删除订单。
export const deleteOrder = async (orderId: string): Promise<OperationResponse> => {
  return runContractRequest(/* signal 是本次订单删除请求的超时与取消控制信号。 */ signal => contractClient.DELETE('/api/v1/orders/{order_id}', {
    params: { path: { order_id: orderId } },
    signal,
  }));
};

// syncOrders 同步订单。
export const syncOrders = async (cookieId?: string, status?: string, options?: OrderRefreshPollOptions): Promise<OrderRefreshResponse> => {
	// start 表示后台订单刷新任务创建响应。
	const start = await runContractRequest(/* signal 是本次订单刷新任务创建请求的超时与取消控制信号。 */ signal => contractClient.POST('/api/v1/orders/refresh', {
		// body 是新版 JSON 筛选条件；服务端仍保留 multipart 兼容解析，但新版不再受上传边界影响。
		body: { cookie_id: cookieId, status },
    signal,
  }), options);
	// cancelOnAbort 在调用方取消轮询时通知服务端停止同一后台任务；取消命令使用独立信号，主请求已取消也能发出。
	const cancelOnAbort = () => {
		void cancelOrderRefreshJob(start.job_id, { timeoutMs: orderRefreshCancelTimeoutMs }).catch(/* 取消请求失败时忽略网络错误，主请求仍按取消语义结束。 */ () => undefined);
	};
	options?.signal?.addEventListener('abort', cancelOnAbort, { once: true });
	// pollLimit 限制前端等待后台任务的轮询次数。
	const pollLimit = options?.pollLimit ?? orderRefreshPollLimit;
	// pollIntervalMs 是本次状态查询之间的等待时长，测试可缩短它验证超时取消而不改变默认产品体验。
	const pollIntervalMs = options?.pollIntervalMs ?? 500;
	// pollIndex 表示当前订单刷新任务状态轮询次数。
	let pollIndex = 0;
	try {
		while (pollIndex < pollLimit) {
		// job 表示当前轮询得到的后台任务状态。
		const job = await runContractRequest(/* signal 是本次订单刷新状态轮询请求的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/orders/refresh/{job_id}', {
      params: { path: { job_id: start.job_id } },
      signal,
    }), options);
		if (job.status === 'succeeded' && job.result) {
			return normalizeOrderRefreshResponse(job.result);
		}
		if (job.status === 'failed' || job.status === 'cancelled') {
			throw new Error(job.error_message || '订单刷新任务失败');
		}
		// waitMs 是下一次任务状态轮询前的等待时间。
			const waitMs = pollIntervalMs;
		await new Promise<void>(/* 轮询等待器负责等待下一次任务状态查询。 */ (resolve, reject) => {
			// abort 负责响应调用方取消轮询。
			const abort = () => {
				globalThis.clearTimeout(timer);
				reject(new Error('请求已取消'));
			};
			// timer 表示当前轮询等待定时器。
			const timer = globalThis.setTimeout(/* 轮询完成回调清理取消监听并结束等待。 */ () => {
				options?.signal?.removeEventListener('abort', abort);
				resolve();
			}, waitMs);
			if (!options?.signal) return;
			if (options.signal.aborted) abort();
			else options.signal.addEventListener('abort', abort, { once: true });
		});
		pollIndex += 1;
		}
	} finally {
		options?.signal?.removeEventListener('abort', cancelOnAbort);
	}
	// finalJob 是前端等待预算耗尽时的最后一次终态读取；此处不取消后台任务，任务可能恰好在最后一个间隔内完成。
	const finalJob = await readOrderRefreshJob(start.job_id, { timeoutMs: orderRefreshCancelTimeoutMs });
	if (finalJob.status === 'succeeded' && finalJob.result) {
		return normalizeOrderRefreshResponse(finalJob.result);
	}
	if (finalJob.status === 'failed' || finalJob.status === 'cancelled') {
		throw new Error(finalJob.error_message || '订单刷新任务失败');
	}
	// 订单已按页增量入库，任务仍由服务端继续（最长三十分钟）；前端只放弃等待，绝不替用户取消它。
	throw new OrderRefreshStillRunningError(start.job_id);
};

/** 读取一次订单刷新任务的持久化状态，供预算耗尽时复查终态。 */
const readOrderRefreshJob = async (jobId: string, options?: RequestControlOptions) =>
	runContractRequest(/* signal 是本次订单刷新状态读取请求的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/orders/refresh/{job_id}', {
    params: { path: { job_id: jobId } },
    signal,
  }), options);

/** 将 response 任务结果转换为稳定 UI 模型；新统计在旧持久化任务中缺失时按零展示。 */
const normalizeOrderRefreshResponse = (response: NonNullable<Awaited<ReturnType<typeof readOrderRefreshJob>>['result']>): OrderRefreshResponse => ({
  ...response,
  summary: {
    ...response.summary,
    restored: response.summary.restored ?? 0,
    reassigned: response.summary.reassigned ?? 0,
  },
});

// cancelOrderRefreshJob 请求取消当前用户的订单刷新后台任务。
export const cancelOrderRefreshJob = async (jobId: string, options?: RequestControlOptions): Promise<OrderRefreshJobCancelResponse> => {
	return runContractRequest(/* signal 是本次订单刷新取消请求的超时与取消控制信号。 */ signal => contractClient.DELETE('/api/v1/orders/refresh/{job_id}', {
    params: { path: { job_id: jobId } },
    signal,
  }), options);
};

// orderPlatformActionTimeoutMs 是会排队等待账号限流并多次访问平台的订单动作超时；默认 30 秒会在平台动作仍在执行时误报失败。
const orderPlatformActionTimeoutMs = 300_000;

// syncSingleOrder 同步单个订单。
export const syncSingleOrder = async (orderId: string): Promise<OrderSingleRefreshResponse> => {
  return runContractRequest(/* signal 是本次单订单刷新请求的超时与取消控制信号。 */ signal => contractClient.POST('/api/v1/orders/{order_id}/refresh', {
    params: { path: { order_id: orderId } },
    signal,
  }), { timeoutMs: orderPlatformActionTimeoutMs });
};

// manualShipOrder 手动发货订单；confirmPriorDelivery 为 true 表示用户已确认订单曾发过货仍要完整发货。
export const manualShipOrder = async (orderIds: string[], shipMode: 'status_only' | 'full_delivery', confirmPriorDelivery = false): Promise<OrderBatchResponse> => {
    // response 是生成契约约束的批量发货 transport DTO，随后归一化为旧 UI 模型。
    const response = await runContractRequest(/* signal 是本次批量发货请求的超时与取消控制信号。 */ signal => contractClient.POST('/api/v1/orders/manual-ship', {
      body: {
        order_ids: orderIds,
        ship_mode: shipMode,
        confirm_prior_delivery: confirmPriorDelivery,
      },
      signal,
    }), { timeoutMs: orderPlatformActionTimeoutMs });
    return normalizeOrderBatchResponse(response);
}

// adjustOrderPrice 修改未付款订单价格；price 是改价后的订单总价（元的十进制文本）。
// 每次调用对应一次平台改价请求，调用方必须自行防止重复提交；失败以 ApiError 抛出，不在此重试。
export const adjustOrderPrice = async (orderId: string, price: string): Promise<OrderPriceAdjustResult> => {
  // response 是生成契约约束的改价 transport DTO，随后归一化为 UI 模型。
  const response = await runContractRequest(/* signal 是本次改价请求的超时与取消控制信号。 */ signal => contractClient.POST('/api/v1/orders/{order_id}/adjust-price', {
    params: { path: { order_id: orderId } },
    body: { price },
    signal,
  }), { timeoutMs: orderPlatformActionTimeoutMs });
  return {
    orderId: response.order_id,
    amount: response.amount,
    status: response.status,
    message: response.message,
  };
};

// normalizeOrderBatchResponse 将生成 transport DTO 转为兼容历史订单页面的受限结果状态。
const normalizeOrderBatchResponse = (response: OrderBatchTransportResponse): OrderBatchResponse => ({
  partial_failure: response.partial_failure,
  message: response.message,
  total: response.total,
  success_count: response.success_count,
  failed_count: response.failed_count,
  results: (response.results || []).map(/* item 是当前待归一化的批量订单结果 DTO。 */ item => ({
    ...item,
    status: item.status === 'failed' || item.status === 'succeeded' || item.status === 'reconciliation_required' || item.status === 'needs_confirmation' ? item.status : undefined,
  })),
});

// getOrderDeliveredCards 读取订单自动发货时发出的卡密；升级前的订单没有记录，返回空数组。
export const getOrderDeliveredCards = async (orderId: string, options?: RequestControlOptions): Promise<OrderDeliveredCard[]> => {
  // result 是订单已发卡密响应，卡密明文只存在于本次请求结果中。
  const result = await runContractRequest(/* signal 绑定当前订单详情弹窗的请求生命周期。 */ signal => contractClient.GET('/api/v1/orders/{order_id}/delivered-cards', {
    params: { path: { order_id: orderId } },
    signal,
  }), options);
  return result.data.map(/* item 是一条传输层售出记录。 */ item => ({
    id: item.id,
    content: item.content,
    status: item.status === 'sold' ? 'sold' : 'reserved',
    cardName: item.card_name,
    deliveredAtMs: (item.sold_at || item.created_at) * 1000,
    cookieId: item.cookie_id,
  }));
};

// toOwnershipApproval 把改挂确认 transport DTO 转为 UI 模型；approved_at 是 Unix 秒。
const toOwnershipApproval = (approval: { /** 订单号。 */ order_id: string; /** 目标账号。 */ target_cookie_id: string; /** 确认时间（秒）。 */ approved_at: number }): OrderOwnershipApproval => ({
  orderId: approval.order_id,
  targetCookieId: approval.target_cookie_id,
  approvedAtMs: approval.approved_at * 1000,
});

// getOrderOwnershipApproval 读取订单详情中待执行的改挂确认，没有时返回 null；options 控制取消。
export const getOrderOwnershipApproval = async (orderId: string, options?: RequestControlOptions): Promise<OrderOwnershipApproval | null> => {
  // result 是订单详情响应，只取其中的改挂确认。
  const result = await runContractRequest(/* signal 绑定当前详情弹窗的请求生命周期。 */ signal => contractClient.GET('/api/v1/orders/{order_id}', {
    params: { path: { order_id: orderId } },
    signal,
  }), options);
  return result.data.ownership_approval ? toOwnershipApproval(result.data.ownership_approval) : null;
};

// approveOrderOwnership 确认把错绑订单改挂到 targetCookieId；只记录确认，不请求平台。
export const approveOrderOwnership = async (orderId: string, targetCookieId: string): Promise<OrderOwnershipApproval> => {
  // result 是保存后的确认响应。
  const result = await runContractRequest(/* signal 是本次确认请求的超时与取消控制信号。 */ signal => contractClient.POST('/api/v1/orders/{order_id}/ownership-approval', {
    params: { path: { order_id: orderId } },
    body: { target_cookie_id: targetCookieId },
    signal,
  }));
  return toOwnershipApproval(result.data);
};

// revokeOrderOwnership 撤销订单的改挂确认；没有确认时幂等成功。
export const revokeOrderOwnership = async (orderId: string): Promise<void> => {
  await runContractRequest(/* signal 是本次撤销请求的超时与取消控制信号。 */ signal => contractClient.DELETE('/api/v1/orders/{order_id}/ownership-approval', {
    params: { path: { order_id: orderId } },
    signal,
  }));
};

// sendOrderReviewGift 在评价卡片漏收时为订单补发一次评价赠品；服务端与评价卡片共用防重，同一订单同一规则最多发送一次。
// 每次调用对应一次补发请求，调用方必须自行防止重复提交；失败以 ApiError 抛出。
export const sendOrderReviewGift = async (orderId: string): Promise<OrderReviewGiftResult> => {
  // result 是补发结果响应。
  const result = await runContractRequest(/* signal 是本次补发请求的超时与取消控制信号。 */ signal => contractClient.POST('/api/v1/orders/{order_id}/review-gift', {
    params: { path: { order_id: orderId } },
    signal,
  }), { timeoutMs: orderPlatformActionTimeoutMs });
  return { status: result.data.status === 'queued' ? 'queued' : 'sent', startedRules: result.data.started_rules };
};
