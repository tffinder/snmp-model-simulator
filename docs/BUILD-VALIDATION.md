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

## v0.1.0 公开发布验证

提交 `7b90d82343823bed206d03cdee49f4a22fb3c548` 的两个 [CI 运行](https://github.com/tffinder/snmp-model-simulator/actions) 全部成功。[Release 运行 52743007365](https://github.com/tffinder/snmp-model-simulator/actions/runs/52743007365) 的 `verify`、`binaries`、`container` 三个任务全部成功。

[v0.1.0 Release](https://github.com/tffinder/snmp-model-simulator/releases/tag/v0.1.0) 已提供六个平台二进制归档、`SHA256SUMS`、两种 Linux 架构的 Docker 离线镜像包及 `DOCKER_SHA256SUMS`，共十个附件。

GitHub Linux runner 实际启动发布的 amd64 容器，通过 Net-SNMP 客户端完成七台设备的 system walk、v1 walk、v2c bulk walk、Counter64、Linux 和 Windows HOST-RESOURCES 采集。采集记录保存在该次运行的 `docker-snmp-validation` artifact。arm64 完成镜像构建、拉取、架构检查及离线包导出；未声称实际运行 arm64 容器。

本机另检查两个 Linux 归档中的 ELF：均为 ELF64 little-endian，amd64 的 `e_machine=62`，arm64 的 `e_machine=183`，均无 `PT_DYNAMIC` / `PT_INTERP` 程序头，与静态构建一致。本机归档生成早于最终发布，最终交付文件以 Release 附件及其校验和为准。

通过未登录 GHCR 的 HTTP 客户端请求匿名 pull token 后，读取 `ghcr.io/tffinder/snmp-model-simulator:v0.1.0` manifest 成功，确认公开可读。发布 manifest 包含：

| 平台 | 镜像 digest |
| --- | --- |
| linux/amd64 | `sha256:647ad80a8681c9e3917115d9da5f71602d4393c1550d2eec3aa0618343ee19f9` |
| linux/arm64 | `sha256:611cf40718e155ac1721901e14a75326d3600b067c623d05bbaa8780f14984d4` |

## v0.1.1 本地回归与批量采集

环境：Windows amd64、AMD Ryzen 5 5600、Go 1.27.5。`go vet -tags=fleet ./...`、`go test -count=1 ./...` 和示例配置校验通过。用 `walk-import` 实际导入 Net-SNMP 无类型空字符串和最大 Counter64，确认导出的 JSON 保留空字符串及十进制字符串 `"18446744073709551615"`。用模拟 DOM 和 API 运行页面脚本，检查草稿保留、HTTP 412 版本冲突和 `9007199254740993` 的精确往返。

单 OID 基准（`go test -run '^$' -bench BenchmarkSingleOID -benchmem ./internal/agent`）：仅计模型查询和响应构造，优化后已预热索引，不含网络和 BER 编解码。

| 每台接口数 | 修复前 | 修复后 | 修复后每次分配 |
| ---: | ---: | ---: | ---: |
| 4 | 2.32 ms | 1.55 µs | 464 B |
| 128 | 131.59 ms | 2.75 µs | 464 B |

用 `go test -tags fleet -count=1 -v -run '^TestLocalFleet$' ./internal/agent` 在本机回环地址启动设备，每台使用独立 UDP 端口、4 个接口，24 路并发。每台每轮用 SNMP v2c 遍历 system 子树，核对 7 个返回项和设备名称，含结束判断共 8 次请求。第一轮包含首次建索引的开销。Linux 如有需要先提高当前 shell 的文件描述符上限（如 `ulimit -Sn 4096`）。

| 设备数 | 第一轮 | 第二轮 | 两轮请求总数 | 错误和丢弃 |
| ---: | ---: | ---: | ---: | ---: |
| 100 | 20.08 ms | 11.50 ms | 1,600 | 0 |
| 500 | 74.33 ms | 45.98 ms | 8,000 | 0 |
| 1,000 | 142.36 ms | 95.13 ms | 16,000 | 0 |

以上是一次本地测试结果，不代表跨网络、完整 MIB 或更大规模下的吞吐量。10,000 台的测试只检查生成配置及自动 MAC 前缀的唯一性。Linux 竞态检查、容器运行及 Net-SNMP 采集请查看 [对应版本的 Release 工作流](https://github.com/tffinder/snmp-model-simulator/actions/workflows/release.yml)。
