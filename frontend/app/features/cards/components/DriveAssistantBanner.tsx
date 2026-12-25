import { ArrowUpRight,PlayCircle,X } from 'lucide-react';
import React from 'react';
import { driveAssistantIconURL,driveAssistantURL } from '../../../../shared/driveAssistant/links';

// supportedDrives 是网盘助手支持的网盘名称。
const supportedDrives = ['夸克', '百度', '迅雷'];

// DriveAssistantBannerProps 描述横幅的两个用户动作。
export interface DriveAssistantBannerProps {
  // onOpenGuide 打开教程弹窗。
  onOpenGuide: () => void;
  // onDismiss 收起横幅。
  onDismiss: () => void;
}

// DriveAssistantBanner 在卡密列表上方介绍 Ydisks 官方的网盘助手，不遮挡列表，可收起。
export const DriveAssistantBanner: React.FC<DriveAssistantBannerProps> = ({ onOpenGuide, onDismiss }) => (
  <section aria-label="Ydisks 网盘助手" className="relative flex flex-col gap-3 overflow-hidden rounded-xl border border-blue-100 bg-gradient-to-r from-blue-50 via-white to-blue-50 p-4 pr-12 sm:flex-row sm:items-center">
    <div className="flex min-w-0 flex-1 items-center gap-3">
      <img src={driveAssistantIconURL} alt="" className="h-11 w-11 shrink-0" />
      <div className="min-w-0">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <h2 className="text-sm font-extrabold text-gray-900">Ydisks 网盘助手</h2>
          <span className="flex gap-1">{supportedDrives.map(/* name 是一个支持的网盘名称。 */ name => <span key={name} className="rounded bg-blue-100 px-1.5 py-0.5 text-[11px] font-bold text-brand">{name}</span>)}</span>
        </div>
        <p className="mt-1 text-xs text-gray-500">把网盘分享链接批量做成闲鱼虚拟商品，填好标题、价格和图片后直传到这里</p>
      </div>
    </div>
    <div className="flex shrink-0 items-center gap-2">
      <button type="button" onClick={onOpenGuide} className="ios-btn-primary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-2 text-sm"><PlayCircle className="h-4 w-4" />查看教程</button>
      <a href={driveAssistantURL} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 rounded-lg px-2.5 py-2 text-sm font-bold text-brand hover:bg-blue-100">了解网盘助手<ArrowUpRight className="h-4 w-4" /></a>
    </div>
    <button type="button" onClick={onDismiss} aria-label="收起网盘助手介绍" title="收起" className="absolute right-3 top-3 rounded-lg p-1.5 text-gray-400 transition-colors hover:bg-gray-100 hover:text-gray-600"><X className="h-4 w-4" /></button>
  </section>
);
