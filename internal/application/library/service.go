package library

// Service 组合图片、模板、发布预检、表格导入与商品克隆用例，各服务独立拥有其依赖和状态。
type Service struct {
	*ImageService
	*TemplateService
	*TemplatePublishService
	*TemplateImportService
	// ProductCloneService 只创建本地模板，不持有发布能力。
	*ProductCloneService
}

// NewService 组合已构造的 images 图片、templates 模板、publish 预检、imports 导入和 clone 克隆服务，无启动副作用。
func NewService(images *ImageService, templates *TemplateService, publish *TemplatePublishService, imports *TemplateImportService, clone *ProductCloneService) *Service {
	return &Service{ImageService: images, TemplateService: templates, TemplatePublishService: publish, TemplateImportService: imports, ProductCloneService: clone}
}
