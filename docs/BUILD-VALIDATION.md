# 构建验证记录

验证日期：2026 年 12 月 30 日（Asia/Shanghai）。本记录只描述已经执行的检查；GitHub Actions 的最终发布结果以对应运行页面为准。

## 本地交付构建

环境为 Windows、PowerShell、官方 Go 1.27.5。Go 下载归档已在使用前与官方 SHA-256 核对。

执行 `scripts/build.ps1 -Version v0.1.0` 成功生成：

- `snmpsim_v0.1.0_linux_amd64.tar.gz`
- `snmpsim_v0.1.0_linux_arm64.tar.gz`
- `snmpsim_v0.1.0_windows_amd64.zip`
- `snmpsim_v0.1.0_windows_arm64.zip`
- `snmpsim_v0.1.0_darwin_amd64.tar.gz`
- `snmpsim_v0.1.0_darwin_arm64.tar.gz`
- `SHA256SUMS`

逐个重新计算归档 SHA-256，与 `SHA256SUMS` 的六条记录全部一致。实际解压并执行 Windows amd64 归档内的 `snmpsim.exe version`、`snmpsim.exe validate -config examples/lab.json`，确认版本信息及七台示例设备配置有效；检查 Linux amd64 tar.gz 包含二进制、示例配置、README 和许可证。

六个平台完成交叉编译不代表六个平台都已进行原生运行测试。本地只运行了 Windows amd64 归档内程序。

## 发布流程检查

使用校验 SHA-256 后的官方 actionlint 1.7.12 对 `ci.yml` 和 `release.yml` 检查通过。PowerShell 脚本通过 AST 语法检查，Bash 脚本通过 `bash -n`。

所有 GitHub Action 引用固定到核查过的官方仓库提交 SHA。Docker 构建及 Linux race detector 由 GitHub Actions 执行；本机没有 Docker 引擎，未宣称本地容器构建成功。二进制归档与容器镜像最终发布需要对应 Release 工作流全部成功。
