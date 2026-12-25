import { useState } from 'react';

// dismissedKey 是横幅收起状态的浏览器存储键。
const dismissedKey = 'ydisks.drive-assistant-banner.v1';

// driveLinkPattern 匹配网盘助手支持的夸克、百度、迅雷网盘分享域名。
const driveLinkPattern = /(?:^|[^a-z0-9.-])(?:pan\.quark\.cn|(?:pan|yun)\.baidu\.com|pan\.xunlei\.com)(?![a-z0-9.-])/i;

// containsDriveLink 判断文本是否含受支持的网盘链接；只在浏览器本地判断，不上传内容。
export const containsDriveLink = (text: string): boolean => driveLinkPattern.test(text);

// readBannerDismissed 读取横幅是否已被收起；浏览器禁用存储时视为未收起。
const readBannerDismissed = (): boolean => {
  try {
    return window.localStorage.getItem(dismissedKey) === 'dismissed';
  } catch {
    return false;
  }
};

// DriveAssistantState 暴露卡密页网盘助手引导的展示状态。
export interface DriveAssistantState {
  // dismissed 表示横幅已收起，此时改为展示标题区的小入口。
  dismissed: boolean;
  // dismiss 收起横幅并记住选择。
  dismiss: () => void;
  // guideOpen 表示教程弹窗已打开。
  guideOpen: boolean;
  // setGuideOpen 打开或关闭教程弹窗。
  setGuideOpen: (open: boolean) => void;
}

// useDriveAssistant 管理横幅收起状态与教程弹窗，收起状态保存在当前浏览器。
export const useDriveAssistant = (): DriveAssistantState => {
  // dismissed 首次渲染时从浏览器存储读取。
  const [dismissed, setDismissed] = useState(readBannerDismissed);
  // guideOpen 保存教程弹窗开关。
  const [guideOpen, setGuideOpen] = useState(false);
  // dismiss 写入失败时仍在本次访问内生效。
  const dismiss = (): void => {
    setDismissed(true);
    try {
      window.localStorage.setItem(dismissedKey, 'dismissed');
    } catch {
      // 浏览器禁用存储时只影响下次访问，不打断当前操作。
    }
  };
  return { dismissed, dismiss, guideOpen, setGuideOpen };
};
