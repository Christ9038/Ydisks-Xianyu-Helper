// security 只公开 OpenAPI 生成的安全中心传输类型；UI 模型属于 security feature。
import type { components } from './generated/schema';

/** SecurityViolationTransport 表示生成的违规记录传输类型。 */
export type SecurityViolationTransport = components['schemas']['SecurityViolationDTO'];
/** SecurityViolationListTransport 表示生成的违规列表响应。 */
export type SecurityViolationListTransport = components['schemas']['SecurityViolationListResponse'];
/** SecurityViolationDetailTransport 表示生成的违规详情传输类型。 */
export type SecurityViolationDetailTransport = components['schemas']['SecurityViolationDetailDTO'];
