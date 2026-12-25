import React,{ useState } from 'react';
import { DriveAssistantGuide } from '../../../../shared/driveAssistant/DriveAssistantGuide';
import { driveAssistantIconURL } from '../../../../shared/driveAssistant/links';
import { containsDriveLink } from '../driveAssistant';

// DriveLinkHintProps 描述情境提示依据的输入内容。
export interface DriveLinkHintProps {
  // content 是用户正在填写的卡密内容，只在本地匹配网盘域名。
  content: string;
}

// DriveLinkHint 仅在内容含网盘链接时显示一行提示；教程叠加在当前弹窗上层，不改动已填内容。
export const DriveLinkHint: React.FC<DriveLinkHintProps> = ({ content }) => {
  // open 表示教程弹窗已打开。
  const [open, setOpen] = useState(false);
  if (!open && !containsDriveLink(content)) return null;
  return (
    <>
      <p className="flex items-start gap-1.5 text-xs leading-5 text-gray-500">
        <img src={driveAssistantIconURL} alt="" className="mt-0.5 h-4 w-4 shrink-0" />
        <span>链接较多时，可以用 Ydisks 网盘助手批量做成虚拟商品，再直传到这里。
          <button type="button" onClick={/* 打开教程。 */ () => setOpen(true)} className="font-bold text-blue-600 hover:underline">查看教程</button>
        </span>
      </p>
      {open && <DriveAssistantGuide onClose={/* 关闭教程，回到原弹窗。 */ () => setOpen(false)} />}
    </>
  );
};
