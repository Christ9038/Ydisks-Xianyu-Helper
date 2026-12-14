// proxies/models 保存账号代理的 UI 模型；它们由 api 适配器从 HTTP DTO 转换而来，不直接代表 DTO。

/** 代理协议。 */
export type ProxyScheme = 'http' | 'https' | 'socks5';

/** 代理最近一次连通性检测结果。 */
export interface ProxyCheck {
  // ok 表示最近一次检测是否成功。
  ok: boolean;
  // ip 是检测到的出口 IP。
  ip: string;
  // latencyMs 是检测耗时（毫秒）。
  latencyMs: number;
  // error 是失败原因（后端已脱敏）。
  error: string;
  // checkedAt 是检测时间的 Unix 秒，0 表示从未检测。
  checkedAt: number;
}

/** 账号代理；永远不含密码，只用 hasPassword 表示是否已保存。 */
export interface AccountProxy {
  // id 是代理标识。
  id: number;
  // name 是标签页标题。
  name: string;
  // scheme 是代理协议。
  scheme: ProxyScheme;
  // host 是代理主机。
  host: string;
  // port 是代理端口。
  port: number;
  // username 是认证用户名。
  username: string;
  // hasPassword 表示是否已保存密码。
  hasPassword: boolean;
  // accountIds 是绑定到该代理的账号 ID。
  accountIds: string[];
  // lastCheck 是最近一次检测结果。
  lastCheck: ProxyCheck;
}

/** 代理表单提交内容。 */
export interface AccountProxyInput {
  // name 是代理名称。
  name: string;
  // scheme 是代理协议。
  scheme: ProxyScheme;
  // host 是代理主机。
  host: string;
  // port 是代理端口。
  port: number;
  // username 是认证用户名。
  username: string;
  // password 为 undefined 表示保持原密码（更新时）。
  password?: string;
  // clearPassword 为 true 时清空已保存的密码。
  clearPassword?: boolean;
  // accountIds 仅创建时有效：创建后立即转入的账号。
  accountIds?: string[];
}

/** 代理变更（创建、更新、转移）的结果。 */
export interface ProxyChangeResult {
  // proxy 是变更后的代理，转移时为空。
  proxy?: AccountProxy;
  // affectedAccountIds 是实际变化的账号。
  affectedAccountIds: string[];
  // routesPending 表示已保存但出站路由刷新失败：受影响账号已暂停出站，系统会自动重试，需要提示用户。
  routesPending: boolean;
  // restartFailures 是重启失败的账号及原因，需要提示用户。
  restartFailures: {
    // accountId 是重启失败的账号。
    accountId: string;
    // message 是失败原因。
    message: string;
  }[];
}
