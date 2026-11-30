// 本文件生成待发布的 npm 包目录：一个主包和每个平台一个二进制包。
// 用法：node packaging/npm/build.mjs --version 1.2.3 [--out dist/npm]
import { execFileSync } from 'node:child_process';
import { copyFileSync, mkdirSync, rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

import { directoryName, mainPackage, platformPackage, platforms } from './platforms.mjs';

/** 仓库根目录。 */
const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');

/** 所有包共用的清单字段；repository 必须与可信发布配置的仓库一致。 */
const shared = {
  license: 'Apache-2.0',
  repository: { type: 'git', url: 'git+https://github.com/Christ9038/Ydisks-Xianyu-Helper.git' },
  homepage: 'https://github.com/Christ9038/Ydisks-Xianyu-Helper',
  publishConfig: { access: 'public' },
};

/** 允许的版本号：x.y.z，可带预发布后缀。 */
const versionPattern = /^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$/;

/** manifests 返回指定版本的全部 package.json 内容，键为包名。 */
export function manifests(version) {
  if (!versionPattern.test(version)) throw new Error(`版本号必须形如 1.2.3：${version}`);
  /** 按包名收集的清单。 */
  const result = {};
  for (const platform of platforms) {
    /** 当前平台包名。 */
    const name = platformPackage(platform);
    result[name] = {
      name,
      version,
      description: `${mainPackage} 的 ${platform.os}-${platform.cpu} 二进制`,
      os: [platform.os],
      cpu: [platform.cpu],
      files: ['bin/'],
      ...shared,
    };
  }
  result[mainPackage] = {
    name: mainPackage,
    version,
    description: 'Ydisks 闲鱼助手管理命令行（ydxianyu-cli），供 AI Agent 与运维脚本使用',
    bin: { 'ydxianyu-cli': 'bin/ydxianyu-cli.js' },
    files: ['bin/'],
    engines: { node: '>=18' },
    // 版本精确锁定，保证启动器与二进制同版本。
    optionalDependencies: Object.fromEntries(platforms.map((platform) => [platformPackage(platform), version])),
    ...shared,
  };
  return result;
}

/** readme 返回包页面说明。 */
function readme(name) {
  if (name !== mainPackage) return `# ${name}\n\n\`${mainPackage}\` 的平台二进制包，请直接安装主包。\n`;
  return `# ${mainPackage}

Ydisks 闲鱼助手的管理命令行客户端。它只通过管理 API 访问你自己部署的服务端。

\`\`\`bash
npm install -g ${mainPackage}
ydxianyu-cli version
ydxianyu-cli help
\`\`\`

建议安装与服务端相同的版本：\`npm install -g ${mainPackage}@<版本>\`。

使用说明见仓库 Wiki 的 AI Agent 接入页面。
`;
}

/** build 清空输出目录，写出全部清单并交叉编译各平台二进制。 */
export function build({ version, out, selected = platforms }) {
  /** 本次版本的全部清单。 */
  const all = manifests(version);
  rmSync(out, { recursive: true, force: true });
  for (const [name, manifest] of Object.entries(all)) {
    /** 当前包的输出目录。 */
    const directory = path.join(out, directoryName(name));
    mkdirSync(path.join(directory, 'bin'), { recursive: true });
    writeFileSync(path.join(directory, 'package.json'), `${JSON.stringify(manifest, null, 2)}\n`);
    writeFileSync(path.join(directory, 'README.md'), readme(name));
    copyFileSync(path.join(root, 'LICENSE'), path.join(directory, 'LICENSE'));
  }
  copyFileSync(
    path.join(root, 'packaging/npm/launcher.cjs'),
    path.join(out, directoryName(mainPackage), 'bin/ydxianyu-cli.js'),
  );
  for (const platform of selected) {
    /** 当前平台二进制的输出路径。 */
    const binary = path.join(
      out,
      directoryName(platformPackage(platform)),
      'bin',
      platform.os === 'win32' ? 'ydxianyu-cli.exe' : 'ydxianyu-cli',
    );
    execFileSync('go', ['build', '-trimpath', `-ldflags=-s -w -X main.version=${version}`, '-o', binary, './cmd/ydxianyu-cli'], {
      cwd: root,
      stdio: 'inherit',
      env: { ...process.env, CGO_ENABLED: '0', GOOS: platform.goos, GOARCH: platform.goarch },
    });
  }
}

/** option 读取 --name value 形式的命令行参数。 */
function option(name) {
  /** 参数名所在下标。 */
  const index = process.argv.indexOf(`--${name}`);
  return index < 0 ? '' : (process.argv[index + 1] ?? '');
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  /** 输出目录，默认 dist/npm。 */
  const out = path.resolve(root, option('out') || 'dist/npm');
  build({ version: option('version'), out });
  console.log(`已生成 npm 包目录：${out}`);
}
