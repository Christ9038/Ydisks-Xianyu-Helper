package adapter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/notify"
)

// ItemDependencies 封装商品目录、发布、批量和同步用例所需的窄适配器构造能力。
// 它只在 adapter 内部持有 Store，避免商品装配依赖通用设施容器。
type ItemDependencies struct {
	// store 是商品适配器共享的数据库入口，不向 Server 或应用层暴露。
	store *db.Store
}

// NewItemDependencies 构造商品专用依赖，并在缺少数据库入口时立即返回错误。
func NewItemDependencies(store *db.Store) (*ItemDependencies, error) {
	if store == nil {
		return nil, errors.New("商品依赖 Store 不能为空")
	}
	return &ItemDependencies{store: store}, nil
}

// NewItemBatchRepository 创建批量发布状态仓储。
func (d *ItemDependencies) NewItemBatchRepository() *ItemBatchRepository {
	if d == nil {
		return nil
	}
	return NewItemBatchRepository(d.store)
}

// NewLibraryImageRepository 创建资源库图片元数据适配器。
func (d *ItemDependencies) NewLibraryImageRepository() *LibraryImageRepository {
	if d == nil {
		return nil
	}
	return NewLibraryImageRepository(d.store)
}

// NewLibraryTemplateRepository 创建商品模板适配器。
func (d *ItemDependencies) NewLibraryTemplateRepository() *LibraryTemplateRepository {
	if d == nil {
		return nil
	}
	return NewLibraryTemplateRepository(d.store)
}

// NewItemBatchPreviewPort 创建批量预检所需的归属和本地文件端口。
func (d *ItemDependencies) NewItemBatchPreviewPort() *ItemBatchPreviewPort {
	if d == nil {
		return nil
	}
	return NewItemBatchPreviewPort(d.store)
}

// NewItemBatchPublishPort 创建批量远端发布端口，并接收平台会话与图片 I/O 回调。
func (d *ItemDependencies) NewItemBatchPublishPort(client func() MTOPClient, logger *slog.Logger, update func(context.Context, string, string), recover func(context.Context, string, error), readFile ReadPublishImageFile, download DownloadPublishImageURL) *ItemBatchPublishPort {
	if d == nil {
		return nil
	}
	return NewItemBatchPublishPort(d.store, client, logger, update, recover, readFile, download)
}

// NewAutoRelistRepository 创建自动上架所需的本地事实仓储（账号开关、归属与商品归属）。
func (d *ItemDependencies) NewAutoRelistRepository() (*AutoRelistRepository, error) {
	if d == nil {
		return nil, fmt.Errorf("商品基础设施依赖未初始化")
	}
	return NewAutoRelistRepository(d.store)
}

// NewItemPublishPort 创建单商品发布与类目推荐共用的平台端口。
func (d *ItemDependencies) NewItemPublishPort(client func() MTOPClient, logger *slog.Logger, update func(context.Context, string, string), recover func(context.Context, string, error) bool) *ItemPublishPort {
	if d == nil {
		return nil
	}
	return NewItemPublishPort(d.store, client, logger, update, recover)
}

// NewItemPublishRepository 创建单商品发布结果仓储。
func (d *ItemDependencies) NewItemPublishRepository() *ItemPublishRepository {
	if d == nil {
		return nil
	}
	return NewItemPublishRepository(d.store)
}

// NewItemCatalogRepository 创建商品目录读写仓储。
func (d *ItemDependencies) NewItemCatalogRepository() *ItemCatalogRepository {
	if d == nil {
		return nil
	}
	return NewItemCatalogRepository(d.store)
}

// NewItemAISettingsRepository 创建商品级 AI 配置仓储。
func (d *ItemDependencies) NewItemAISettingsRepository() *ItemAISettingsRepository {
	if d == nil {
		return nil
	}
	return NewItemAISettingsRepository(d)
}

// NewItemSyncRepository 创建商品同步端口，并接收平台会话回调。
func (d *ItemDependencies) NewItemSyncRepository(client func() MTOPClient, logger *slog.Logger, update func(context.Context, string, string), recover func(context.Context, string, error)) *ItemSyncRepository {
	if d == nil {
		return nil
	}
	return NewItemSyncRepository(d.store, client, logger, update, recover)
}

// NewSecurityRecovery 创建由安全中心查询与违规轮询共用的后台续期执行器；recoverSession 可能阻塞到续期结束。
func (d *ItemDependencies) NewSecurityRecovery(hold *SecurityHold, recoverSession func(context.Context, string, error) bool) *SecurityRecovery {
	if d == nil {
		return nil
	}
	return NewSecurityRecovery(d.store, hold, recoverSession)
}

// NewSecurityHold 创建由安全中心查询与违规轮询共用的账号阻断记录。
func (d *ItemDependencies) NewSecurityHold() *SecurityHold {
	if d == nil {
		return nil
	}
	return NewSecurityHold(d.store)
}

// NewSecurityRepository 创建安全中心只读查询适配器。
func (d *ItemDependencies) NewSecurityRepository(client func() MTOPClient, logger *slog.Logger, update func(context.Context, string, string), recovery *SecurityRecovery, hold *SecurityHold) *SecurityRepository {
	if d == nil {
		return nil
	}
	return NewSecurityRepository(d.store, client, logger, update, recovery, hold)
}

// NewSecurityMonitor 创建安全中心违规轮询 worker。
func (d *ItemDependencies) NewSecurityMonitor(client func() MTOPClient, notifier *notify.Notifier, logger *slog.Logger, update func(context.Context, string, string), recovery *SecurityRecovery, hold *SecurityHold, interval time.Duration) *SecurityMonitor {
	if d == nil {
		return nil
	}
	return NewSecurityMonitor(d.store, client, notifier, logger, update, recovery, hold, interval)
}
