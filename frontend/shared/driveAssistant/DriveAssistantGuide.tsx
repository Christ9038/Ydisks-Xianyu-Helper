import { ArrowUpRight,Play,X } from 'lucide-react';
import React from 'react';
import { createPortal } from 'react-dom';
import { driveAssistantIconURL,driveAssistantURL,driveAssistantVideoURL } from './links';

// guideSteps 与官方视频教程的四步一致；summary 是视频原话，how 是网盘助手和本项目里的对应操作。
const guideSteps = [
  { title: '整理分享链接', summary: '把网盘里的分享链接整理出来', how: '在网盘助手的批量分享结果、“我的分享”或转存历史里，点“导出为虚拟商品”。' },
  { title: '配置商品', summary: '每条链接配上标题、价格和商品图片', how: '导出为“本地资源库”，逐个编辑商品，也可以勾选后批量设置。' },
  { title: '自动发货', summary: '设置买家付款后自动发货的链接和提取码', how: '点“直传闲鱼助手”，选择把文案写进卡密，或使用发货模板。' },
  { title: '发布上架', summary: '发布到闲鱼上架', how: '回到这里，在“本地资源库”勾选传好的商品，点“发布所选”。' },
];

// DriveAssistantGuideProps 描述教程弹窗的关闭回调。
export interface DriveAssistantGuideProps {
  // onClose 关闭教程，不影响下层弹窗中已填写的内容。
  onClose: () => void;
}

// DriveAssistantGuide 展示 Ydisks 网盘助手的虚拟商品流程；视频只以外链打开，不嵌入第三方播放器。
export const DriveAssistantGuide: React.FC<DriveAssistantGuideProps> = ({ onClose }) => createPortal(
  <div className="modal-overlay-centered">
    <div className="modal-container" role="dialog" aria-modal="true" aria-labelledby="drive-guide-title">
      <div className="modal-header flex items-center justify-between gap-4">
        <div className="flex min-w-0 items-center gap-3">
          <img src={driveAssistantIconURL} alt="" className="h-12 w-12 shrink-0" />
          <div className="min-w-0">
            <h3 id="drive-guide-title" className="text-xl font-extrabold text-gray-900">Ydisks 网盘助手</h3>
            <p className="mt-1 text-sm text-gray-500">把网盘链接批量做成闲鱼虚拟商品，四步走完</p>
          </div>
        </div>
        <button type="button" onClick={onClose} aria-label="关闭网盘助手教程" className="rounded-xl p-2 transition-colors hover:bg-gray-100"><X className="h-5 w-5 text-gray-500" /></button>
      </div>
      <div className="modal-body space-y-5">
        <a href={driveAssistantVideoURL} target="_blank" rel="noopener noreferrer" aria-label="在哔哩哔哩观看视频教程"
          className="group relative flex items-center gap-4 overflow-hidden rounded-xl bg-gradient-to-br from-brand-light to-brand-highlight p-5 text-white sm:p-6">
          <span className="flex h-14 w-14 shrink-0 items-center justify-center rounded-full bg-on-accent/20 ring-1 ring-on-accent/40 transition-transform group-hover:scale-110"><Play className="ml-0.5 h-6 w-6 fill-current" /></span>
          <span className="relative min-w-0">
            <span className="block text-xs font-bold opacity-80">视频教程 · 哔哩哔哩</span>
            <span className="mt-1 block text-base font-extrabold leading-6">快速把网盘链接做成闲鱼虚拟商品，这套SOP可能是你需要的。</span>
            <span className="mt-1 inline-flex items-center gap-1 text-xs opacity-90">在新标签页打开<ArrowUpRight className="h-3.5 w-3.5" /></span>
          </span>
        </a>
        <ol className="grid gap-3 sm:grid-cols-2">
          {guideSteps.map(/* title、summary、how 是当前步骤的内容，index 用于显示序号。 */ ({ title, summary, how }, index) => (
            <li key={title} className="rounded-xl border border-gray-100 bg-surface-muted p-4">
              <div className="flex items-center gap-2.5">
                <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-brand text-sm font-extrabold text-on-accent">{index + 1}</span>
                <h4 className="text-base font-extrabold text-gray-900">{title}</h4>
              </div>
              <p className="mt-2.5 text-sm font-bold leading-6 text-gray-700">{summary}</p>
              <p className="mt-1 text-xs leading-5 text-gray-500">{how}</p>
            </li>
          ))}
        </ol>
        <div className="space-y-1.5 text-xs leading-5 text-gray-500">
          <p><strong className="text-gray-700">首次直传：</strong>在这里的“API 管理”签发访问令牌，填到网盘助手的“设置 → 闲鱼助手”。</p>
          <p><strong className="text-gray-700">只要卡密：</strong>导出为“卡密组”，再到“卡密库存”用“批量导入”上传。</p>
          <p>Ydisks 网盘助手是 Ydisks 的官方工具，支持夸克、百度、迅雷网盘，完整功能需要订阅。本项目是可与它配合使用的开源第三方组件。</p>
        </div>
      </div>
      <div className="modal-footer">
        <div className="flex w-full flex-col gap-3 sm:flex-row">
          <a href={driveAssistantVideoURL} target="_blank" rel="noopener noreferrer" className="flex flex-1 items-center justify-center rounded-xl bg-gray-100 px-5 py-3 font-bold text-gray-700 transition-colors hover:bg-gray-200">看视频教程</a>
          <a href={driveAssistantURL} target="_blank" rel="noopener noreferrer" className="ios-btn-primary flex flex-1 items-center justify-center gap-1.5 rounded-xl px-5 py-3">前往网盘助手<ArrowUpRight className="h-4 w-4" /></a>
        </div>
      </div>
    </div>
  </div>,
  document.body,
);
