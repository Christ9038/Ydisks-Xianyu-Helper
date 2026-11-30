#!/usr/bin/env node
// 本文件是 npm 主包的命令入口：定位当前平台的二进制包并原样转交参数、标准流、信号与退出码。
'use strict';

const { spawn } = require('node:child_process');
const path = require('node:path');

/** 主包名，平台包名在其后追加 -<os>-<cpu>。 */
const mainPackage = '@ydisks/ydxianyu-cli';

/** binaryPath 返回当前平台二进制的绝对路径；平台不支持或平台包缺失时抛错。 */
function binaryPath(platform = process.platform, arch = process.arch, resolve = require.resolve) {
  /** 当前平台对应的二进制包名。 */
  const packageName = `${mainPackage}-${platform}-${arch}`;
  /** 平台包清单文件的路径。 */
  let manifest;
  try {
    manifest = resolve(`${packageName}/package.json`);
  } catch {
    throw new Error(
      `找不到平台包 ${packageName}。当前平台可能不受支持，或安装时禁用了可选依赖（--omit=optional / --no-optional）。`,
    );
  }
  return path.join(path.dirname(manifest), 'bin', platform === 'win32' ? 'ydxianyu-cli.exe' : 'ydxianyu-cli');
}

/** main 启动二进制并以它的退出状态结束；退出码 3、4 对调用方有含义，必须保持原值。 */
function main() {
  /** 待执行的二进制路径。 */
  let binary;
  try {
    binary = binaryPath();
  } catch (error) {
    console.error(error.message);
    process.exit(1);
  }
  /** 子进程直接继承标准流，令牌和请求体不经过 Node 缓冲。 */
  const child = spawn(binary, process.argv.slice(2), { stdio: 'inherit', windowsHide: true });
  /** 需要转交给子进程的终止信号。 */
  const signals = ['SIGINT', 'SIGTERM', 'SIGHUP'];
  /** 各信号的转发回调，退出前需要移除。 */
  const forwarders = signals.map((signal) => {
    /** 当前信号的转发回调。 */
    const forward = () => child.kill(signal);
    process.on(signal, forward);
    return [signal, forward];
  });
  child.on('error', (error) => {
    console.error(`无法启动 ${binary}：${error.message}`);
    process.exit(1);
  });
  child.on('exit', (code, signal) => {
    for (const [name, forward] of forwarders) process.removeListener(name, forward);
    if (signal) {
      process.kill(process.pid, signal);
      return;
    }
    process.exit(code ?? 1);
  });
}

module.exports = { binaryPath };

if (require.main === module) main();
