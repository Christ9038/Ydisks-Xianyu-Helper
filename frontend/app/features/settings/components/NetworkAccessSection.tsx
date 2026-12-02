import React from 'react';
import { useNetworkAccess } from '../useNetworkAccess';

// NetworkAccessSection 展示“允许局域网访问”开关；只有桌面安装版返回可配置状态时才渲染。
export const NetworkAccessSection: React.FC = () => {
  // access 是开关状态与保存动作。
  const access = useNetworkAccess();
  if (!access.state?.configurable) return null;
  // port 是当前监听端口，用于提示其他设备的访问地址。
  const port = access.state.listenAddr.slice(access.state.listenAddr.lastIndexOf(':') + 1);

  return (
    <div className="rounded-xl border border-amber-200 bg-amber-50 p-4">
      <label className="flex items-start gap-3 cursor-pointer">
        <input
          type="checkbox"
          className="mt-1"
          aria-label="允许局域网访问"
          checked={access.state.allowLanAccess}
          disabled={access.saving}
          onChange={/* 当前回调立即保存开关值。 */ event => void access.toggle(event.target.checked)}
        />
        <span>
          <span className="block text-sm font-bold text-amber-900">允许局域网访问</span>
          <span className="mt-1 block text-xs leading-5 text-amber-800">
            开启后，同一局域网内的设备可用 http://本机IP:{port} 打开管理页面。连接未加密，请仅在可信网络开启并使用强密码。切换后立即保存，无需点击“保存所有配置”。
          </span>
        </span>
      </label>
      {access.state.restartRequired && (
        <p role="status" className="mt-2 text-xs font-bold text-amber-900">已保存，重启后台服务后生效（桌面托盘菜单中的“重启服务”）。</p>
      )}
      {access.error && <p role="alert" className="mt-2 text-xs text-red-600">{access.error}</p>}
    </div>
  );
};
