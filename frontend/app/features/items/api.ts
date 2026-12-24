import type { PublishLocation } from './models';
import {
AccountDetail,
BatchCancelResponse,
BatchIDResponse,
CategoryRecommendationResponse,
Item,
ItemAISettings,
ItemDetailResponse,
ItemGroupBatchAssignResult,
ItemGroupMember,
ItemGroupSummary,
ItemStock,
ItemStockUpdate,
ItemPublishBatchPreviewResponse,
ItemPublishBatchResponse,
ItemPublishResponse,ItemSyncResponse,
OperationResponse,
ShippingRule
} from './models';
import { ApiError, type RequestControlOptions } from '../../../shared/http/client';
import { contractClient, contractMultipartBody, runContractRequest } from '../../../shared/api-contract/client';
import { collectionFrom } from '../../../shared/http/contract';
import { filenameFromContentDisposition } from '../../../shared/browser/download';
import type { PublishSkuRow, PublishSpec } from '../../../shared/ui/publish/publishSpecs';
export type * from './models';
import { getPublishLocations as queryPublishLocations,type PublishLocationRequestOptions } from './amapLocation';

/** cloneProductTemplate 返回新建本地模板的身份；请求只读源商品，不发布，取消随 options.signal 传递。 */
export const cloneProductTemplate = async (accountId: string, itemId: string, name: string, options?: RequestControlOptions): Promise<{ /** id 是资源库模板主键。 */ id: number; /** name 是资源库备注名。 */ name: string }> => {
  /** response 是经过共享契约客户端读取的模板 DTO，商品页只保留成功结果身份。 */
  const response = await runContractRequest(/* signal 控制单次商品克隆的取消与最长等待。 */ signal => contractClient.POST('/api/v1/library/product-templates/clone-product', { body: { account_id: accountId, item_id: itemId, name }, signal }), { timeoutMs: 120_000, ...options });
  return { id: response.id, name: response.name };
};

/** 商品账号筛选器读取非敏感账号摘要。 */
export const getAccountDetails = async (options?: RequestControlOptions): Promise<AccountDetail[]> => runContractRequest(/* signal 控制商品页账号摘要请求的取消和超时。 */ signal => contractClient.GET('/api/v1/accounts/details', { signal }), options);

/** 商品页面读取自动化发货规则的兼容列表。 */
export const getShippingRules = async (options?: RequestControlOptions): Promise<ShippingRule[]> => runContractRequest(/* signal 控制商品页规则读取请求的取消和超时。 */ signal => contractClient.GET('/api/v1/automation-rules', { signal }), options) as unknown as Promise<ShippingRule[]>;

// getPublishLocations 通过 feature API 边界读取地点，并把取消/超时控制传入地图服务。
export const getPublishLocations = (longitude: number, latitude: number, options?: PublishLocationRequestOptions): Promise<PublishLocation[]> => queryPublishLocations(longitude, latitude, options);
export type { PublishLocation } from './models';

// itemErrorMessage 将统一 HTTP 错误码归一为商品 feature 可执行的用户提示。
export const itemErrorMessage = (error: unknown, fallback: string): string => {
  if (error instanceof ApiError) {
    switch (error.code) {
      case 'stock_permission_missing':
        return '发布失败：该账号没有库存发布权限，无法按库存数量发布商品。请换账号或先在闲鱼确认库存能力。';
      case 'conflict':
      case 'item_conflict':
        return '商品状态已发生变化，请刷新后重试。';
      case 'external_result_unknown':
      case 'manual_review_required':
        return '平台结果暂时无法确认，请先人工核对闲鱼状态，再决定是否重试。';
      case 'retryable':
      case 'temporarily_unavailable':
        return '平台暂时不可用，请稍后重试。';
      default:
        return error.message || fallback;
    }
  }
  if (error instanceof Error) return error.message;
  // message 保存兼容 API 错误对象中的文本说明。
  const message = typeof error === 'object' && error !== null && 'message' in error ? (error as { /** message 是兼容错误对象中的文本说明。 */ message?: unknown }).message : undefined;
  return typeof message === 'string' ? message : fallback;
};
// Items
// normalizeBooleanFlag 归一化布尔标记。
const normalizeBooleanFlag = (value: unknown): boolean =>
    value === true || value === 1 || value === '1';

// getItems 读取商品列表。
export const getItems = async (cookieId?: string, options?: RequestControlOptions): Promise<Item[]> => {
    // res 接口响应结果，用于当前 API 处理流程。
    const res = await runContractRequest(/* signal 控制商品列表请求的取消和超时。 */ signal => contractClient.GET('/api/v1/items', { params: { query: { cookie_id: cookieId } }, signal }), options) as unknown;
    // items 商品列表，用于当前 API 处理流程。
    const items = collectionFrom<Item>(res, ['items', 'data', 'results']);
    return items.map(/* 当前回调用于处理集合元素或接口响应。 */ (item: any) => ({
      ...item,
      id: item.id || `${item.cookie_id}-${item.item_id}`,
      is_multi_spec: normalizeBooleanFlag(item.is_multi_spec),
      is_multi_qty_ship: normalizeBooleanFlag(item.is_multi_qty_ship ?? item.multi_quantity_delivery),
      multi_quantity_delivery: normalizeBooleanFlag(item.multi_quantity_delivery ?? item.is_multi_qty_ship),
    }));
}

// getItemAISettings 在用户打开配置弹窗时读取单件商品的完整 AI 配置。
export const getItemAISettings = async (cookieId: string, itemId: string, options?: RequestControlOptions): Promise<ItemAISettings> => {
    // response 是生成契约约束的商品级 AI 配置传输对象。
    const response = await runContractRequest(/* signal 控制商品级 AI 配置读取的取消和超时。 */ signal => contractClient.GET('/api/v1/items/{cookie_id}/{item_id}/ai-settings', {
      params: { path: { cookie_id: cookieId, item_id: itemId } },
      signal,
    }), options);
    return { ai_override: response.ai_override, item_context: response.item_context };
}

// updateItemAISettings 保存单件商品的 AI 覆盖状态和专属资料。
export const updateItemAISettings = async (cookieId: string, itemId: string, settings: ItemAISettings, options?: RequestControlOptions): Promise<ItemAISettings> => {
    // response 是服务端保存后返回的规范化商品级 AI 配置。
    const response = await runContractRequest(/* signal 控制商品级 AI 配置保存的取消和超时。 */ signal => contractClient.PUT('/api/v1/items/{cookie_id}/{item_id}/ai-settings', {
      params: { path: { cookie_id: cookieId, item_id: itemId } },
      body: settings,
      signal,
    }), options);
    return { ai_override: response.ai_override, item_context: response.item_context };
}

// getItemStock 在用户打开库存弹窗时读取商品当前库存（一次平台请求，不在列表加载时自动调用）。
export const getItemStock = async (cookieId: string, itemId: string, options?: RequestControlOptions): Promise<ItemStock> => {
    // response 是生成契约约束的库存传输对象。
    const response = await runContractRequest(/* signal 控制库存读取的取消和超时。 */ signal => contractClient.GET('/api/v1/items/{cookie_id}/{item_id}/stock', {
      params: { path: { cookie_id: cookieId, item_id: itemId } },
      signal,
    }), options);
    return {
      itemId: response.data.item_id,
      multiSpec: response.data.multi_spec,
      quantity: response.data.quantity,
      skus: response.data.skus.map(/* sku 是库存接口返回的一行规格。 */ sku => ({ key: sku.key, label: sku.label, priceCents: sku.price_cents, quantity: sku.quantity })),
    };
}

// updateItemStock 提交库存修改（服务端先读后写，两次平台请求，失败不重试）。
export const updateItemStock = async (cookieId: string, itemId: string, update: ItemStockUpdate, options?: RequestControlOptions): Promise<void> => {
    await runContractRequest(/* signal 控制库存修改的取消和超时。 */ signal => contractClient.PUT('/api/v1/items/{cookie_id}/{item_id}/stock', {
      params: { path: { cookie_id: cookieId, item_id: itemId } },
      body: {
        quantity: update.quantity,
        expected_quantity: update.expectedQuantity,
        skus: update.skus?.map(/* row 是需要提交的一行规格库存修改。 */ row => ({ key: row.key, quantity: row.quantity, expected_quantity: row.expectedQuantity })),
      },
      signal,
    }), options);
}

// isItemStockChangedError 判断库存修改是否因平台库存已变化而被拒绝，此时界面应要求用户重新读取。
export const isItemStockChangedError = (error: unknown): boolean => error instanceof ApiError && error.code === 'item_stock_changed';

// itemPlatformActionTimeoutMs 是需要排队限流并多次访问平台的商品动作超时；默认 30 秒会在平台仍在执行时误报失败，诱导用户重复发布。
const itemPlatformActionTimeoutMs = 300_000;

// syncItemsFromAccount 从账号同步商品。
export const syncItemsFromAccount = async (cookieId: string): Promise<ItemSyncResponse> => {
    return runContractRequest(/* signal 控制商品同步请求的取消和超时。 */ signal => contractClient.POST('/api/v1/items/get-all-from-account', { body: { cookie_id: cookieId } as never, signal }), { timeoutMs: itemPlatformActionTimeoutMs }) as unknown as Promise<ItemSyncResponse>;
}

// deleteItem 删除商品。
export const deleteItem = async (cookieId: string, itemId: string): Promise<OperationResponse> => {
    return runContractRequest(/* signal 控制商品删除请求的取消和超时。 */ signal => contractClient.DELETE('/api/v1/items/{cookie_id}/{item_id}', { params: { path: { cookie_id: cookieId, item_id: itemId } }, signal }));
}

// createItem 创建商品。
export const createItem = async (cookieId: string, data: Partial<Item>): Promise<OperationResponse> => {
    return runContractRequest(/* signal 控制商品创建请求的取消和超时。 */ signal => contractClient.POST('/api/v1/items/{cookie_id}', { params: { path: { cookie_id: cookieId } }, body: data as never, signal }));
}

// publishItem 发布商品。
export const publishItem = async (form: {
    /** cookie_id 表示登录凭证标识。 */ cookie_id: string;
    /** title 表示标题。 */ title: string;
    /** description 表示描述。 */ description: string;
    /** price 表示售价。 */ price: string;
    /** original_price 表示原始售价。 */ original_price?: string;
    /** quantity 表示待发布商品的件数，提交前会转换为表单字符串。 */ quantity: string | number;
    /** postage_mode 表示运费模式。 */ postage_mode: string;
    /** postage 表示运费。 */ postage?: string;
	/** images 表示图片列表。 */ images: File[];
	/** specs 表示商品规格维度及其规格值。 */ specs?: PublishSpec[];
	/** skuRows 表示规格组合的价格和库存。 */ skuRows?: PublishSkuRow[];
	/** location 表示地址。 */ location?: PublishLocation;
	/** category 表示用户选中的闲鱼类目；省略时由后端自动识别并使用电子资料兜底。 */ category?: {
	  /** cat_id 表示闲鱼类目主键。 */ cat_id: string;
	  /** cat_name 表示闲鱼类目名称。 */ cat_name: string;
	  /** channel_cat_id 表示闲鱼频道类目主键。 */ channel_cat_id?: string;
	  /** tb_cat_id 表示可选淘宝类目主键。 */ tb_cat_id?: string;
	};
}): Promise<ItemPublishResponse> => {
    // body 请求体，用于当前 API 处理流程。
    const body = new FormData();
    body.set('cookie_id', form.cookie_id);
    body.set('title', form.title);
    body.set('description', form.description);
    body.set('price', form.price);
    body.set('original_price', form.original_price || '');
    body.set('quantity', String(form.quantity));
    body.set('postage_mode', form.postage_mode);
    body.set('postage', form.postage || '');
	if (form.location) body.set('location', JSON.stringify(form.location));
    if (form.category) {
	  body.set('category_id', form.category.cat_id);
	  body.set('category_name', form.category.cat_name);
	  body.set('channel_category_id', form.category.channel_cat_id || '');
	  body.set('tb_category_id', form.category.tb_cat_id || '');
	}
    if (form.specs?.length && form.skuRows?.length) {
      // specImages 保存规格值图片，并按下标与 itemProperties 中的 image_index 对应。
      const specImages: File[] = [];
      // itemProperties 保存与闲鱼官方发布请求一致的规格维度和规格值结构。
      const itemProperties = form.specs.map(/* spec 转换为官方规格维度 DTO。 */ spec => ({
        propertyName: spec.name.trim(),
        supportImage: spec.supportImage,
        propertyValues: spec.values.filter(/* value 筛选非空规格值。 */ value => value.value.trim()).map(/* value 转换为官方规格值 DTO。 */ value => {
          // imageIndex 表示该规格值图片在 spec_images multipart 字段中的位置。
          const imageIndex = spec.supportImage && value.image ? specImages.push(value.image) - 1 : -1;
          return { propertyValue: value.value.trim(), ...(imageIndex >= 0 ? { image_index: imageIndex } : {}) };
        }),
      }));
      // itemSkuList 保存每个组合的官方 propertyList、price 和 quantity 字段。
      const itemSkuList = form.skuRows.map(/* row 转换为官方 SKU 行 DTO。 */ row => ({
        price: row.price,
        quantity: Number(row.quantity),
        propertyList: row.valueLabels.map(/* valueText、index 组成当前 SKU 的规格对。 */ (valueText, index) => ({ propertyText: form.specs?.[index]?.name.trim() || '', valueText })),
      }));
      body.set('item_properties', JSON.stringify(itemProperties));
      body.set('item_sku_list', JSON.stringify(itemSkuList));
      // specImage 表示当前待上传到规格图片字段的文件。
      for (const /* specImage 表示当前待上传到规格图片字段的文件。 */ specImage of specImages) body.append('spec_images', specImage);
	}
    for (const // file 上传文件，用于当前 API 处理流程。
file of form.images) {
      body.append('images', file);
    }
    return runContractRequest(/* signal 控制商品发布上传请求的取消和超时。 */ signal => contractClient.POST('/api/v1/items/publish', { body: contractMultipartBody(body), signal }), { timeoutMs: itemPlatformActionTimeoutMs }) as unknown as Promise<ItemPublishResponse>;
}

// recommendPublishCategory 推荐商品发布分类。
export const recommendPublishCategory = async (cookieId: string, keyword: string, options?: RequestControlOptions): Promise<CategoryRecommendationResponse> => {
    // 类目推荐成功响应使用共享 CategoryRecommendationResponse。
    // category 字段保留平台类目 ID、名称和频道类目 ID。
    // tb_cat_id 继续保持可选，兼容电子资料类目。
    // 请求仍携带账号 ID 和关键词。
    // 失败响应由共享 HTTP 错误结构处理。
    // 该类型收口不改变凭证刷新和错误处理。
    // 前端批量发布流程可直接复用 category。
    // 旧路径继续由现有 Vite 代理转发。
	return runContractRequest(/* signal 控制商品类目推荐请求的取消和超时。 */ signal => contractClient.POST('/api/v1/items/publish-categories/recommend', { body: { cookie_id: cookieId, keyword } as never, signal }), options) as unknown as Promise<CategoryRecommendationResponse>;
};

// previewItemPublishBatch 预览商品批量发布。
export const previewItemPublishBatch = async (form: {
    /** file 表示上传文件。 */ file: File;
    /** imagesZip 表示图片压缩包。 */ imagesZip?: File | null;
    /** defaultCookieId 表示默认账号凭证标识。 */ defaultCookieId?: string;
    /** fallbackCategory 表示备用分类。 */ fallbackCategory: {
      /** catId 表示分类标识。 */ catId: string;
      /** catName 表示分类名称。 */ catName: string;
      /** channelCatId 表示渠道分类标识。 */ channelCatId?: string;
      /** tbCatId 表示淘宝分类标识。 */ tbCatId?: string;
    };
	/** location 表示地址。 */ location?: PublishLocation;
	/** publishIntervalSeconds 表示最终商品发布之间的最小间隔秒数。 */
	publishIntervalSeconds?: number;
}, options?: RequestControlOptions): Promise<ItemPublishBatchPreviewResponse> => {
    // body 请求体，用于当前 API 处理流程。
    const body = new FormData();
    body.set('file', form.file);
    if (form.imagesZip) body.set('images_zip', form.imagesZip);
    if (form.defaultCookieId) body.set('default_cookie_id', form.defaultCookieId);
    body.set('fallback_category_id', form.fallbackCategory.catId);
    body.set('fallback_category_name', form.fallbackCategory.catName);
    body.set('fallback_channel_category_id', form.fallbackCategory.channelCatId || '');
    body.set('fallback_tb_category_id', form.fallbackCategory.tbCatId || '');
	if (form.location) body.set('location', JSON.stringify(form.location));
	body.set('publish_interval_seconds', String(form.publishIntervalSeconds ?? 5));
	return runContractRequest(/* signal 控制批量发布预览上传的取消和超时。 */ signal => contractClient.POST('/api/v1/items/publish-batches/preview', { body: contractMultipartBody(body), signal }), options) as unknown as Promise<ItemPublishBatchPreviewResponse>;
}

// startItemPublishBatch 启动商品批量发布。
export const startItemPublishBatch = async (previewId: string, options?: RequestControlOptions): Promise<BatchIDResponse> => {
	return runContractRequest(/* signal 控制批量发布启动请求的取消和超时。 */ signal => contractClient.POST('/api/v1/items/publish-batches', { body: { preview_id: previewId } as never, signal }), options) as unknown as Promise<BatchIDResponse>;
}

// getItemPublishBatch 读取商品发布批次。
export const getItemPublishBatch = async (batchId: string, options?: RequestControlOptions): Promise<ItemPublishBatchResponse> => {
	return runContractRequest(/* signal 控制批量发布状态读取的取消和超时。 */ signal => contractClient.GET('/api/v1/items/publish-batches/{batch_id}', { params: { path: { batch_id: batchId } }, signal }), options) as unknown as Promise<ItemPublishBatchResponse>;
}

// getItemPublishBatches 读取商品发布批次列表。
export const getItemPublishBatches = async (limit = 20, options?: RequestControlOptions): Promise<ItemPublishBatchResponse[]> => {
    // res 接口响应结果，用于当前 API 处理流程。
    const res = await runContractRequest(/* signal 控制批量发布列表读取的取消和超时。 */ signal => contractClient.GET('/api/v1/items/publish-batches', { params: { query: { limit } }, signal }), options) as unknown;
    return collectionFrom<ItemPublishBatchResponse>(res, ['batches', 'data', 'items']);
}

// deleteItemPublishBatch 删除商品发布批次。
export const deleteItemPublishBatch = async (batchId: string, options?: RequestControlOptions): Promise<OperationResponse> => {
	return runContractRequest(/* signal 控制批量发布删除请求的取消和超时。 */ signal => contractClient.DELETE('/api/v1/items/publish-batches/{batch_id}', { params: { path: { batch_id: batchId } }, signal }), options);
}

// cancelItemPublishBatch 取消商品发布批次。
export const cancelItemPublishBatch = async (batchId: string, options?: RequestControlOptions): Promise<BatchCancelResponse> => {
	return runContractRequest(/* signal 控制批量发布取消请求的取消和超时。 */ signal => contractClient.POST('/api/v1/items/publish-batches/{batch_id}/cancel', { params: { path: { batch_id: batchId } }, body: {} as never, signal }), options) as unknown as Promise<BatchCancelResponse>;
}

// retryFailedItemPublishBatch 重试失败的商品发布任务。
export const retryFailedItemPublishBatch = async (batchId: string, options?: RequestControlOptions): Promise<BatchIDResponse> => {
	return runContractRequest(/* signal 控制批量发布重试请求的取消和超时。 */ signal => contractClient.POST('/api/v1/items/publish-batches/{batch_id}/retry-failed', { params: { path: { batch_id: batchId } }, body: {} as never, signal }), options) as unknown as Promise<BatchIDResponse>;
}

// updateItem 更新商品。
export const updateItem = async (cookieId: string, itemId: string, data: Partial<Item>): Promise<OperationResponse> => {
    return runContractRequest(/* signal 控制商品更新请求的取消和超时。 */ signal => contractClient.PUT('/api/v1/items/{cookie_id}/{item_id}', { params: { path: { cookie_id: cookieId, item_id: itemId } }, body: data as never, signal }));
}

/** 读取指定账号与商品的详情，用于编辑器恢复表单，并将生成传输 DTO 保持在 feature adapter 边界。 */
export const getItemDetail = async (accountID: string, itemID: string): Promise<ItemDetailResponse> => {
  // response 保存已由 OpenAPI 路径类型约束的商品详情传输响应。
  const response = await runContractRequest(/* signal 控制商品详情请求的取消和超时。 */ signal => contractClient.GET('/api/v1/items/{cookie_id}/{item_id}', { params: { path: { cookie_id: accountID, item_id: itemID } }, signal }));
  return response;
};

/** ItemExportFile 是商品列表导出文件及服务端建议的文件名。 */
export interface ItemExportFile {
  /** blob 是 CSV 文件内容。 */
  blob: Blob;
  /** filename 取自 Content-Disposition，缺失时使用默认名。 */
  filename: string;
}

// exportItems 下载商品列表 CSV；cookieId 为空时导出当前用户全部账号的商品。只读本地数据库，不请求平台。
export const exportItems = async (cookieId: string, options?: RequestControlOptions): Promise<ItemExportFile> => {
  // disposition 保存成功响应的 Content-Disposition，用于还原服务端生成的文件名。
  let disposition = '';
  // blob 是以二进制方式读取的 CSV 内容。
  const blob = await runContractRequest<Blob>(/* 导出请求回调：signal 绑定本次导出请求的生命周期。 */ async signal => {
    // result 是 parseAs=blob 的原始契约响应，二进制成功类型与生成类型的 string 不同，故在此处收窄。
    const result = await contractClient.GET('/api/v1/items/export', {
      params: { query: cookieId ? { cookie_id: cookieId } : {} },
      parseAs: 'blob',
      signal,
    });
    disposition = result.response.headers.get('Content-Disposition') ?? '';
    return result as unknown as { /* data 是二进制正文。 */ data?: Blob; /* error 是契约错误体。 */ error?: unknown; /* response 是原始响应。 */ response: Response };
  }, { timeoutMs: 120_000, ...options });
  return { blob, filename: filenameFromContentDisposition(disposition, 'items.csv') };
};

// normalizeItemGroupMembers 把服务端分组成员归一为账号-商品组合：优先 items/members 的
// {cookie_id,item_id} 记录；只有旧 item_ids 时账号记为空串，匹配退化为只看商品标识。
const normalizeItemGroupMembers = (dto: Record<string, unknown>): ItemGroupMember[] => {
  // members 保存去重后的成员组合，顺序与服务端一致。
  const members: ItemGroupMember[] = [];
  // seen 记录已收录的账号-商品键，避免重复成员。
  const seen = new Set<string>();
  // pushMember 收录一件成员，空商品标识与重复组合直接丢弃；cookieId、itemId 是成员的账号与商品标识。
  const pushMember = (cookieId: string, itemId: string) => {
    if (!itemId) return;
    // memberKey 是成员的账号-商品键。
    const memberKey = `${cookieId}-${itemId}`;
    if (seen.has(memberKey)) return;
    seen.add(memberKey);
    members.push({ cookieId, itemId });
  };
  // rawMembers 是服务端返回的成员记录数组，字段名 items 与 members 都接受。
  const rawMembers = Array.isArray(dto.items) ? dto.items : Array.isArray(dto.members) ? dto.members : null;
  if (rawMembers) {
    for (const /* candidate 是服务端返回的一条成员记录候选。 */ candidate of rawMembers) {
      if (typeof candidate === 'string' || typeof candidate === 'number') {
        pushMember('', String(candidate).trim());
      } else if (candidate && typeof candidate === 'object') {
        // record 是成员记录对象，账号与商品标识字段的下划线与驼峰写法都接受。
        const record = candidate as Record<string, unknown>;
        // cookieId 是成员所属账号标识，缺失时为空串。
        const cookieId = typeof record.cookie_id === 'string' || typeof record.cookie_id === 'number' ? String(record.cookie_id).trim()
          : typeof record.cookieId === 'string' || typeof record.cookieId === 'number' ? String(record.cookieId).trim() : '';
        // itemId 是成员商品标识，缺失时为空串并被丢弃。
        const itemId = typeof record.item_id === 'string' || typeof record.item_id === 'number' ? String(record.item_id).trim()
          : typeof record.itemId === 'string' || typeof record.itemId === 'number' ? String(record.itemId).trim() : '';
        pushMember(cookieId, itemId);
      }
    }
    return members;
  }
  if (Array.isArray(dto.item_ids)) {
    for (const /* candidate 是旧形状的单个成员商品标识候选。 */ candidate of dto.item_ids) {
      if (typeof candidate === 'string' || typeof candidate === 'number') pushMember('', String(candidate).trim());
    }
  }
  return members;
};

// normalizeItemGroupSummary 把服务端分组 DTO 归一为列表摘要，只保留展示与成员字段。
const normalizeItemGroupSummary = (raw: unknown): ItemGroupSummary => {
  // dto 是待归一的分组对象，写入接口可能以 data/group 包裹返回，先解开一层。
  const dto = (raw && typeof raw === 'object' && !Array.isArray(raw) ? raw : {}) as Record<string, unknown>;
  // inner 是解开包裹后的分组对象本体，无包裹时就是 dto 本身。
  const inner = (dto.data && typeof dto.data === 'object' && !Array.isArray(dto.data) ? dto.data
    : dto.group && typeof dto.group === 'object' && !Array.isArray(dto.group) ? dto.group : dto) as Record<string, unknown>;
  return {
    id: typeof inner.id === 'string' || typeof inner.id === 'number' ? String(inner.id) : '',
    name: typeof inner.name === 'string' ? inner.name : '',
    enabled: inner.enabled === true,
    members: normalizeItemGroupMembers(inner),
  };
};

// getItemGroups 读取商品分组摘要（含跨账号成员），供商品列表展示与改组；只读本地数据，不请求平台。
export const getItemGroups = async (options?: RequestControlOptions): Promise<ItemGroupSummary[]> => {
    // response 是分组列表的原始响应，裸数组与包裹形状一并兼容。
    const response = await runContractRequest(/* signal 控制商品分组列表读取的取消和超时。 */ signal => contractClient.GET('/api/v1/item-groups', { signal }), options) as unknown;
    return collectionFrom<unknown>(response, ['groups', 'data', 'items']).map(normalizeItemGroupSummary);
}

// assignItemGroup 把单个商品移入指定分组，groupId 为空表示移出全部分组；返回改组后的分组标识。
export const assignItemGroup = async (cookieId: string, itemId: string, groupId: string, options?: RequestControlOptions): Promise<string> => {
    // response 是生成契约约束的改组结果传输对象。
    const response = await runContractRequest(/* signal 控制单商品改组请求的取消和超时。 */ signal => contractClient.PUT('/api/v1/items/{cookie_id}/{item_id}/group', {
      params: { path: { cookie_id: cookieId, item_id: itemId } },
      body: { group_id: groupId },
      signal,
    }), options);
    return response.group_id;
}

// createItemGroup 只新建一个分组标签：默认停用且不带 Agent 地址，
// 其余 Agent 字段补零值，启用与地址留到 Agent 页配置；返回新建分组摘要。
export const createItemGroup = async (name: string, options?: RequestControlOptions): Promise<ItemGroupSummary> => {
    // response 是服务端确认的新建分组原始响应。
    const response = await runContractRequest(/* signal 控制新建分组标签请求的取消和超时。 */ signal => contractClient.POST('/api/v1/item-groups', {
      body: {
        name: name.trim(),
        enabled: false,
        endpoint_url: '',
        request_timeout_seconds: 0,
        max_session_seconds: 0,
        order_context_enabled: false,
        protocol: 'fastgpt',
        model: '',
        system_prompt: '',
        token_action: 'retain',
        token: '',
      },
      signal,
    }), options) as unknown;
    return normalizeItemGroupSummary(response);
}

// renameItemGroup 只修改分组名称，不触碰该组 Agent 配置与成员。
export const renameItemGroup = async (groupId: string, name: string, options?: RequestControlOptions): Promise<void> => {
    await runContractRequest(/* signal 控制分组改名请求的取消和超时。 */ signal => contractClient.PUT('/api/v1/item-groups/{group_id}/name', {
      params: { path: { group_id: groupId } },
      body: { name: name.trim() },
      signal,
    }), options);
}

// deleteItemGroup 删除分组；组内商品回到未分组，该组 Agent 配置一并删除。
export const deleteItemGroup = async (groupId: string, options?: RequestControlOptions): Promise<void> => {
    await runContractRequest(/* signal 控制删除分组请求的取消和超时。 */ signal => contractClient.DELETE('/api/v1/item-groups/{group_id}', {
      params: { path: { group_id: groupId } },
      signal,
    }), options);
}

// assignItemsGroupChunk 提交不超过服务端单次上限的一批改组，商品可跨账号，
// groupId 为空表示批量移出全部分组；返回服务端确认的改组结果。
const assignItemsGroupChunk = async (items: ItemGroupMember[], groupId: string, options?: RequestControlOptions): Promise<ItemGroupBatchAssignResult> => {
    // response 是批量改组结果的原始响应，字段缺失时按入参兜底。
    const response = await runContractRequest(/* signal 控制批量改组请求的取消和超时。 */ signal => contractClient.PUT('/api/v1/items/group/batch', {
      body: {
        group_id: groupId,
        items: items.map(/* item 是本批要改组的一件商品，账号与商品标识成对提交。 */ item => ({ cookie_id: item.cookieId, item_id: item.itemId })),
      },
      signal,
    }), options) as unknown;
    // dto 是批量改组结果对象，包裹形状先解开一层。
    const dto = (response && typeof response === 'object' && !Array.isArray(response) ? response : {}) as Record<string, unknown>;
    // inner 是解开 data 包裹后的结果本体。
    const inner = (dto.data && typeof dto.data === 'object' && !Array.isArray(dto.data) ? dto.data : dto) as Record<string, unknown>;
    return {
      groupId: typeof inner.group_id === 'string' ? inner.group_id : groupId,
      itemCount: typeof inner.item_count === 'number' ? inner.item_count : items.length,
    };
}

// ITEM_GROUP_BATCH_LIMIT 与服务端单次批量改组的商品数量上限一致。
const ITEM_GROUP_BATCH_LIMIT = 1000;

// assignItemsGroupBatch 把任意数量的商品按服务端上限分批、依次改组；某批失败即抛出，
// 之前批次已经生效，调用方应重新读取分组。
export const assignItemsGroupBatch = async (items: ItemGroupMember[], groupId: string, options?: RequestControlOptions): Promise<ItemGroupBatchAssignResult> => {
    // itemCount 累计服务端确认改组的商品数。
    let itemCount = 0;
    // confirmedGroupId 是服务端确认的目标分组。
    let confirmedGroupId = groupId;
    for (let /* start 是当前批次首件下标。 */ start = 0; start === 0 || start < items.length; start += ITEM_GROUP_BATCH_LIMIT) {
      // result 是当前批次的改组结果。
      const result = await assignItemsGroupChunk(items.slice(start, start + ITEM_GROUP_BATCH_LIMIT), groupId, options);
      itemCount += result.itemCount;
      confirmedGroupId = result.groupId;
    }
    return { groupId: confirmedGroupId, itemCount };
};
