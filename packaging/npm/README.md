# ydxianyu-cli 的 npm 分发（维护者说明）

主包 `@ydisks/ydxianyu-cli` 只含 Node 启动器；二进制在 6 个平台包中，经 `optionalDependencies` 按系统安装。不使用安装脚本。版本号等于正式版标签去掉 `v`。

## 本地验证

```bash
node --test packaging/npm/npm.test.mjs
node packaging/npm/build.mjs --version 0.0.0-local
node packaging/npm/publish.mjs --dry-run
```

## 发布

`release.yml` 在正式版本审批发布成功后发布 npm 包，使用可信发布，不保存令牌。前提：

1. npmjs.com 上 7 个包都已配置 Trusted Publisher：GitHub Actions，仓库 `Christ9038/Ydisks-Xianyu-Helper`，工作流 `release.yml`，Environment 留空。
2. GitHub 仓库 Actions 变量 `NPM_PUBLISH=true`。未设置时 npm 任务跳过，不影响正式发布。

发布中途失败可重跑该任务，已发布的版本会跳过。
