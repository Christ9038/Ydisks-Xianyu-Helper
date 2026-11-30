// 本文件验证 npm 分发的清单、发布顺序与启动器行为，不访问网络。
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { chmodSync, copyFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

import { manifests } from './build.mjs';
import { mainPackage, platformPackage, platforms } from './platforms.mjs';
import { publishArguments, publishOrder } from './publish.mjs';

/** 以 CommonJS 方式加载启动器。 */
const require = createRequire(import.meta.url);
/** 启动器导出的路径解析函数。 */
const { binaryPath } = require('./launcher.cjs');
/** 本目录绝对路径。 */
const here = path.dirname(fileURLToPath(import.meta.url));

test('主包精确依赖全部平台包且版本一致', () => {
  /** 测试版本的清单。 */
  const all = manifests('1.2.3');
  assert.equal(Object.keys(all).length, platforms.length + 1);
  assert.deepEqual(
    all[mainPackage].optionalDependencies,
    Object.fromEntries(platforms.map((platform) => [platformPackage(platform), '1.2.3'])),
  );
  for (const platform of platforms) {
    /** 当前平台包清单。 */
    const manifest = all[platformPackage(platform)];
    assert.deepEqual([manifest.os, manifest.cpu], [[platform.os], [platform.cpu]]);
    assert.equal(manifest.publishConfig.access, 'public');
  }
  assert.equal(all[mainPackage].scripts, undefined, '不得依赖安装脚本');
  assert.throws(() => manifests('v1.2.3'), /版本号/);
  assert.throws(() => manifests(''), /版本号/);
});

test('主包最后发布，预发布版本不占用 latest', () => {
  assert.equal(publishOrder().at(-1), mainPackage);
  assert.deepEqual(publishArguments('1.2.3', false), ['publish', '--access', 'public']);
  assert.deepEqual(publishArguments('1.2.3-rc.1', true), ['publish', '--access', 'public', '--tag', 'next', '--dry-run']);
});

test('启动器按平台定位二进制，缺少平台包时说明原因', () => {
  /** 模拟解析出的清单路径。 */
  const resolve = (request) => path.join('/modules', path.dirname(request), 'package.json');
  assert.equal(
    binaryPath('win32', 'x64', resolve),
    path.join('/modules', `${mainPackage}-win32-x64`, 'bin', 'ydxianyu-cli.exe'),
  );
  assert.throws(
    () => binaryPath('sunos', 'x64', () => { throw new Error('missing'); }),
    /ydxianyu-cli-sunos-x64/,
  );
});

test('启动器原样传递参数、标准输入与退出码', { skip: process.platform === 'win32' }, () => {
  /** 模拟安装后的 node_modules 根目录。 */
  const root = mkdtempSync(path.join(tmpdir(), 'ydcli-npm-'));
  try {
    /** 假平台包目录。 */
    const platformDirectory = path.join(root, 'node_modules', `${mainPackage}-${process.platform}-${process.arch}`);
    mkdirSync(path.join(platformDirectory, 'bin'), { recursive: true });
    writeFileSync(path.join(platformDirectory, 'package.json'), '{}');
    /** 回显参数与标准输入、以 4 退出的假二进制。 */
    const fake = path.join(platformDirectory, 'bin', 'ydxianyu-cli');
    writeFileSync(fake, '#!/bin/sh\necho "$@"\ncat\nexit 4\n');
    chmodSync(fake, 0o755);
    /** 复制到模拟主包中的启动器。 */
    const launcher = path.join(root, 'node_modules', mainPackage, 'bin', 'ydxianyu-cli.js');
    mkdirSync(path.dirname(launcher), { recursive: true });
    copyFileSync(path.join(here, 'launcher.cjs'), launcher);
    /** 启动器执行结果。 */
    const result = spawnSync(process.execPath, [launcher, 'orders', 'list'], { input: 'body', encoding: 'utf8' });
    assert.equal(result.status, 4);
    assert.equal(result.stdout, 'orders list\nbody');
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});
