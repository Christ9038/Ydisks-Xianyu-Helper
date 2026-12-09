import { useCallback,useEffect,useRef,useState } from 'react';
import { downloadBlob } from '../../../shared/browser/download';
import { exportItems } from './api';

// ItemExportState 描述商品列表导出的进行状态与操作。
export interface ItemExportState {
  // exporting 表示导出请求正在进行，期间忽略重复点击。
  exporting: boolean;
  // error 是最近一次导出失败的提示，再次导出时清空。
  error: string | null;
  // runExport 导出 cookieId 对应账号的商品；空字符串表示全部账号。
  runExport: (cookieId: string) => Promise<void>;
}

// useItemExport 管理商品列表导出：同一时间只允许一个导出请求，卸载时取消进行中的请求且不再触发下载。
export const useItemExport = (): ItemExportState => {
  // exporting 表示导出进行中。
  const [exporting, setExporting] = useState(false);
  // error 保存最近一次失败提示。
  const [error, setError] = useState<string | null>(null);
  // activeController 保存进行中的导出请求控制器，兼作同步的重复点击闸门。
  const activeController = useRef<AbortController | null>(null);

  useEffect(
    // 卸载清理：取消进行中的导出，避免离开页面后仍弹出下载。
    () => /* 卸载清理：中止仍在进行的导出请求。 */ () => activeController.current?.abort(),
    [],
  );

  // runExport 发起导出；已有导出进行中时忽略重复点击。
  const runExport = useCallback(/* exportAction 触发商品导出。 */ async (cookieId: string) => {
    if (activeController.current) return;
    // controller 绑定本次导出请求。
    const controller = new AbortController();
    activeController.current = controller;
    setExporting(true);
    setError(null);
    try {
      // file 是服务端生成的 CSV 文件。
      const file = await exportItems(cookieId, { signal: controller.signal });
      if (!controller.signal.aborted) downloadBlob(file.blob, file.filename);
    } catch (/* failure 是导出请求或下载失败的原因。 */ failure: unknown) {
      if (!controller.signal.aborted) setError(failure instanceof Error && failure.message ? failure.message : '导出商品失败');
    } finally {
      activeController.current = null;
      if (!controller.signal.aborted) setExporting(false);
    }
  }, []);

  return { exporting, error, runExport };
};
