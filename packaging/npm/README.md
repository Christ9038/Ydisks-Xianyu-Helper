# ydxianyu-cli 的 npm 分发（维护者说明）

主包 `@ydisks/ydxianyu-cli` 只含 Node 启动器；二进制在 6 个平台包中，经 `optionalDependencies` 按系统安装。不使用安装脚本。版本号等于正式版标签去掉 `v`。

## 本地验证

```bash
node --test packaging/npm/npm.test.mjs
node packaging/npm/build.mjs --version 0.0.0-local
node packaging/npm/publish.mjs --dry-run
```

## 首次发布（只做一次，需人工）

可信发布只能在包已存在时配置，因此第一个版本要在本机发布。在待发布的正式版标签上执行：

```bash
npm login                                   # 账户需开启两步验证
node packaging/npm/build.mjs --version 1.2.3
node packaging/npm/publish.mjs              # 按提示完成 7 次发布的验证
```

中途失败可直接重跑，已发布的版本会跳过。

## 之后交给发布流程

1. 在 npmjs.com 为 7 个包分别添加 Trusted Publisher：GitHub Actions，仓库 `Christ9038/Ydisks-Xianyu-Helper`，工作流 `release.yml`，Environment 留空。
2. 在 GitHub 仓库 Settings → Secrets and variables → Actions → Variables 新建 `NPM_PUBLISH=true`。

之后 `release.yml` 在正式版本审批发布成功后自动发布 npm 包，不需要保存令牌。未设置该变量时 npm 任务跳过，不影响正式发布。
