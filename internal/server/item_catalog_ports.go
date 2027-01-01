package server

import (
	"context"
	"time"

	itemapp "xianyu-go/internal/application/items"
)

// itemCatalogApplication 返回商品目录读取用例。
func (server *Server) itemCatalogApplication() ItemCatalogPort {
	return server.applicationServiceSet().itemCatalog
}

// itemCatalogMutationApplication 返回商品目录写入用例。
func (server *Server) itemCatalogMutationApplication() ItemCatalogMutationPort {
	return server.applicationServiceSet().itemCatalogMutation
}

// ItemCatalogPort 定义商品目录读取能力。
type ItemCatalogPort interface {
	ListForUser(context.Context, int64, string) ([]itemapp.CatalogItem, error)
	ListByCookie(context.Context, string) ([]itemapp.CatalogItem, error)
	Get(context.Context, string, string) (itemapp.CatalogItem, error)
	// ExportCSV 导出用户可见的商品列表 CSV；cookieID 非空时只导出该账号，调用方须先校验账号归属。
	ExportCSV(context.Context, int64, string, time.Time) (itemapp.CatalogExport, error)
}

// ItemCatalogMutationPort 定义商品目录写入能力。
type ItemCatalogMutationPort interface {
	Create(context.Context, string, itemapp.CatalogWriteInput) error
	Update(context.Context, string, string, itemapp.CatalogPatchInput) error
	Delete(context.Context, string, string) error
	SetMultiSpec(context.Context, string, string, bool) error
	SetMultiQuantity(context.Context, string, string, bool) error
}
