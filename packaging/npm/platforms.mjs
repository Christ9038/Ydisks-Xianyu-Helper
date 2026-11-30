// 本文件是 npm 分发的平台与包名清单，打包、发布和测试共用。

/** 主包名；用户安装与 npx 都使用它。 */
export const mainPackage = '@ydisks/ydxianyu-cli';

/** 支持的平台：os、cpu 采用 Node 命名，goos、goarch 采用 Go 命名。 */
export const platforms = [
  { os: 'darwin', cpu: 'arm64', goos: 'darwin', goarch: 'arm64' },
  { os: 'darwin', cpu: 'x64', goos: 'darwin', goarch: 'amd64' },
  { os: 'linux', cpu: 'arm64', goos: 'linux', goarch: 'arm64' },
  { os: 'linux', cpu: 'x64', goos: 'linux', goarch: 'amd64' },
  { os: 'win32', cpu: 'arm64', goos: 'windows', goarch: 'arm64' },
  { os: 'win32', cpu: 'x64', goos: 'windows', goarch: 'amd64' },
];

/** platformPackage 返回指定平台的二进制包名。 */
export function platformPackage({ os, cpu }) {
  return `${mainPackage}-${os}-${cpu}`;
}

/** directoryName 把带作用域的包名转换为输出目录名。 */
export function directoryName(packageName) {
  return packageName.split('/').pop();
}
