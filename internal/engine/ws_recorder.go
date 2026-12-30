package engine

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"xianyu-go/internal/db"
)

// wsRecorder 负责 WebSocket 报文诊断记录的有界队列和后台写入生命周期。
// once 保护单次启动；done 是写入 worker 的 Context-aware Join 信号，组件锁不覆盖数据库 I/O。
// wsRecorder 用于本次流程后续判断的wsRecorder
type wsRecorder struct {
	// store 提供 WebSocket 报文持久化 repository。
	store *db.Store
	// cookieID 是报文所属账号标识。
	cookieID string
	// logger 记录队列丢弃和数据库写入错误。
	logger *slog.Logger
	// once 保证同一个账号运行时只启动一个 recorder worker。
	once sync.Once
	// done 在 recorder worker 退出时关闭，供 Context-aware 等待直接选择而不创建旁路 goroutine。
	done chan struct{}
	// started 表示 recorder worker 是否实际启动；未启动的 recorder 无需等待。
	started atomic.Bool
	// queue 是有界的报文内存队列，满时丢弃诊断记录而不阻塞 WS。
	queue chan db.WSMessage
	// cleanupEvery 仅供测试缩短保留期清理周期；零值使用默认周期。
	cleanupEvery time.Duration
}

// newWSRecorder 构造 WebSocket 报文记录组件；数据库能力缺失时返回 nil。
func newWSRecorder(store *db.Store, cookieID string, logger *slog.Logger) *wsRecorder {
	if store == nil || store.WSMessages == nil {
		return nil
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &wsRecorder{
		store:    store,
		cookieID: cookieID,
		logger:   logger,
		queue:    make(chan db.WSMessage, 256),
		done:     make(chan struct{}),
	}
}

// callback 返回供 WebSocket 底层写入报文的非阻塞回调。
func (r *wsRecorder) callback() func(direction, rawText, parsedJSON, parseStatus, errMsg string) {
	if r == nil || r.queue == nil {
		return nil
	}
	return func(direction, rawText, parsedJSON, parseStatus, errMsg string) {
		// message 是当前待写入的 WebSocket 诊断报文。
		message := db.WSMessage{
			CookieID:    r.cookieID,
			Direction:   direction,
			RawText:     truncateWSRecord(rawText, WSRecordMaxRawText),
			ParsedJSON:  truncateWSRecord(parsedJSON, WSRecordMaxParsedJSON),
			MessageKind: "",
			ParseStatus: parseStatus,
			Error:       errMsg,
		}
		select {
		case r.queue <- message:
		default:
			r.logger.Warn("WS 报文记录队列已满，丢弃诊断记录", "cookie_id", r.cookieID, "direction", direction)
		}
	}
}

// start 启动 recorder worker；重复调用只保留一个 worker。
func (r *wsRecorder) start(ctx context.Context) {
	if r == nil || r.store == nil || r.queue == nil {
		return
	}
	r.once.Do(func() {
		r.started.Store(true)
		go func() {
			defer close(r.done)
			r.cleanupExpired(ctx)
			// cleanupTicker 让长期运行的账号持续执行保留期清理，而不是只在启动时清理一次。
			cleanupTicker := time.NewTicker(r.cleanupInterval())
			defer cleanupTicker.Stop()

			// ticker 定期触发队列刷盘。
			ticker := time.NewTicker(WSRecordFlushInterval)
			defer ticker.Stop()
			// batch 是当前批次待写入的报文。
			batch := make([]db.WSMessage, 0, WSRecordBatchSize)
			// flush 将当前批次写入 repository，I/O 不在组件锁内执行。
			flush := func() {
				if len(batch) == 0 {
					return
				}
				// writeCtx 是本次批量写入的有限时长上下文。
				writeCtx, cancel := context.WithTimeout(ctx, WSRecordWriteTimeout)
				// err 是批量写入失败的原因。
				err := r.store.WSMessages.AddBatch(writeCtx, batch)
				cancel()
				if err != nil && ctx.Err() == nil {
					r.logger.Warn("记录 WS 报文失败", "cookie_id", r.cookieID, "count", len(batch), "err", err)
				}
				batch = batch[:0]
			}
			for {
				select {
				case <-ctx.Done():
					return
				case // message 用于本次流程后续判断的消息
				message := <-r.queue:
					batch = append(batch, message)
					if len(batch) >= WSRecordBatchSize {
						flush()
					}
				case <-ticker.C:
					flush()
				case <-cleanupTicker.C:
					r.cleanupExpired(ctx)
				}
			}
		}()
	})
}

// waitContext 在 ctx 约束内等待 recorder worker 退出；数据库写入异常阻塞时及时把停止超时交给调用方。
func (r *wsRecorder) waitContext(ctx context.Context) bool {
	if r == nil {
		return true
	}
	if !r.started.Load() {
		return true
	}
	if ctx == nil {
		return false
	}
	// done 表示 recorder worker 已经退出，供当前等待调用选择上下文超时或正常完成。
	done := r.done
	if done == nil {
		return true
	}
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// wsRecordCleanupInterval 是长期运行期间清理过期报文的周期。
const wsRecordCleanupInterval = time.Hour

// cleanupInterval 返回保留期清理周期；测试可通过 cleanupEvery 缩短。
func (r *wsRecorder) cleanupInterval() time.Duration {
	if r.cleanupEvery > 0 {
		return r.cleanupEvery
	}
	return wsRecordCleanupInterval
}

// cleanupExpired 删除本账号超过保留期的报文；失败只记录日志，下个周期继续。
func (r *wsRecorder) cleanupExpired(ctx context.Context) {
	// cleanupCtx、cancel 限制单次清理的数据库时间。
	cleanupCtx, cancel := context.WithTimeout(ctx, WSRecordWriteTimeout)
	defer cancel()
	// deleted、err 是清理条数及失败原因。
	deleted, err := r.store.WSMessages.DeleteBefore(cleanupCtx, r.cookieID, time.Now().Add(-WSRecordRetention))
	if err != nil {
		if ctx.Err() == nil {
			r.logger.Warn("清理过期 WS 报文失败", "cookie_id", r.cookieID, "err", err)
		}
		return
	}
	if deleted > 0 {
		r.logger.Debug("已清理过期 WS 报文", "cookie_id", r.cookieID, "deleted", deleted)
	}
}

// truncateWSRecord 按字节上限截断诊断文本，保留 UTF-8 字符边界并标记截断，
// 避免平台推送的超大同步帧长期占满诊断表。
func truncateWSRecord(text string, limit int) string {
	// len(text) 超过上限时才截断，短文本原样返回。
	if limit <= 0 || len(text) <= limit {
		return text
	}
	// end 回退到合法 UTF-8 字符起点，避免截断产生非法编码。
	end := limit
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + "...[truncated]"
}
