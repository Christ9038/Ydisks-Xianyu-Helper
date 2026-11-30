// 本文件发布 build.mjs 生成的包：先发平台包，最后发主包，避免主包指向尚不存在的依赖。
// 用法：node packaging/npm/publish.mjs [--dir dist/npm] [--dry-run]
import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { pathToFileURL } from 'node:url';

import { directoryName, mainPackage, platformPackage, platforms } from './platforms.mjs';

/** publishOrder 返回发布顺序，主包固定在最后。 */
export function publishOrder() {
  return [...platforms.map(platformPackage), mainPackage];
}

/** publishArguments 返回单个包的 npm publish 参数；预发布版本不能占用 latest 标签。 */
export function publishArguments(version, dryRun) {
  /** 基础发布参数。 */
  const args = ['publish', '--access', 'public'];
  if (version.includes('-')) args.push('--tag', 'next');
  if (dryRun) args.push('--dry-run');
  return args;
}

/** published 判断该版本是否已在仓库中，重跑发布时据此跳过。 */
function published(name, version) {
  try {
    return execFileSync('npm', ['view', `${name}@${version}`, 'version'], { stdio: ['ignore', 'pipe', 'ignore'], shell: process.platform === 'win32' })
      .toString()
      .trim() === version;
  } catch {
    return false;
  }
}

/** publish 逐个发布；任一包失败立即中止，主包因此不会越过缺失的平台包。 */
function publish(directory, dryRun) {
  // 先确认七个包全部齐备且版本一致，再开始任何发布。
  /** 待发布的包信息。 */
  const entries = publishOrder().map((name) => {
    /** 包目录。 */
    const cwd = path.join(directory, directoryName(name));
    /** 包清单。 */
    const manifest = JSON.parse(readFileSync(path.join(cwd, 'package.json'), 'utf8'));
    if (name !== mainPackage) {
      /** 平台二进制文件名。 */
      const binary = name.includes('-win32-') ? 'ydxianyu-cli.exe' : 'ydxianyu-cli';
      if (!existsSync(path.join(cwd, 'bin', binary))) throw new Error(`缺少二进制：${name}`);
    }
    return { name, cwd, version: manifest.version };
  });
  if (new Set(entries.map((entry) => entry.version)).size !== 1) throw new Error('各包版本不一致');
  for (const { name, cwd, version } of entries) {
    if (!dryRun && published(name, version)) {
      console.log(`跳过已发布版本：${name}@${version}`);
      continue;
    }
    execFileSync('npm', publishArguments(version, dryRun), { cwd, stdio: 'inherit', shell: process.platform === 'win32' });
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  /** --dir 参数所在下标。 */
  const index = process.argv.indexOf('--dir');
  publish(path.resolve(index < 0 ? 'dist/npm' : process.argv[index + 1]), process.argv.includes('--dry-run'));
}
