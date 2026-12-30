# 部署、构建与发布

直接使用已发布的 Linux 二进制或 Docker 镜像，请从[中文使用手册](USER-GUIDE.md)开始；本页补充部署布局、源码构建和发布流程。

交付以 Linux 二进制与 Linux Docker 镜像为主；Release 同时提供 amd64 和 arm64 架构，另附 Windows / macOS 开发用构建。

## 二进制部署

Release 归档提供 `linux`、`windows`、`darwin` 与 `amd64`、`arm64` 的六种组合，并附带示例配置、README 和 MIT 许可证。下载后应核对 `SHA256SUMS`：

```sh
sha256sum -c SHA256SUMS --ignore-missing
```

Windows PowerShell 可用 `Get-FileHash .\snmpsim_v0.1.0_windows_amd64.zip -Algorithm SHA256` 与校验文件比较。归档内的 `examples/lab.json` 可复制为独立实验配置；固定工作目录后运行 `snmpsim serve -config /path/to/lab.json`，便于服务管理和备份。

Linux 的一个 systemd 示例（先创建 `snmpsim` 用户并赋予 `/var/lib/snmpsim` 写权限）：

```ini
[Unit]
Description=SNMP Model Simulator
After=network.target

[Service]
User=snmpsim
WorkingDirectory=/var/lib/snmpsim
EnvironmentFile=-/etc/snmpsim.env
ExecStart=/usr/local/bin/snmpsim serve -config /var/lib/snmpsim/lab.json -http 127.0.0.1:8080
Restart=on-failure
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=/var/lib/snmpsim

[Install]
WantedBy=multi-user.target
```

默认示例使用高位 UDP 端口，无需 root。原生进程若监听 UDP 161，应按操作系统配置端口绑定权限，例如 Linux 服务的 `CAP_NET_BIND_SERVICE`。监听独立 IP 前，需要由管理员配置本机地址；本程序不会修改网卡、路由或防火墙。

## Docker 端口和持久化

默认镜像配置在容器内监听 `0.0.0.0:1161`～`0.0.0.0:1167`。UDP 映射必须带 `/udp`。例如将第一台设备以宿主 UDP 161 对外提供：

```sh
docker run -d --name snmpsim \
  -p 127.0.0.1:8080:8080/tcp -p 161:1161/udp \
  -v snmpsim-data:/data \
  ghcr.io/tffinder/snmp-model-simulator:latest
```

仅映射的端口可从容器外采集；其余设备仍可在页面显示但没有宿主入口。Windows / macOS 的 Docker Desktop 提供 Linux 容器运行环境，本项目发布的是 Linux 容器镜像，Windows 主机模型不要求运行 Windows 容器。

Compose 使用持久化目录 `/data`。它保留配置及用户放入的 walk 文件，初次空卷从镜像复制示例文件；已有卷不会自动被升级镜像覆盖。通过页面导出配置可单独备份。若改用宿主目录绑定，应确保容器 UID/GID `65532:65532` 可以写入配置文件及所在目录，便于原子保存。

同一宿主 IP 的多个端口足以验证支持自定义 SNMP 端口的采集器。若采集器要求每台设备都是独立 IP/UDP 161，可采用以下布局：

1. 在 Linux 测试主机或隔离测试网络中分配实验地址。
2. 在配置中为每台设备填写 `IP:161`，避免重复和与真实 SNMP 服务冲突。
3. 使用原生二进制，或在 Linux 上使用合适的 host / macvlan 网络。
4. 从真实采集机确认每个 IP 的路由、防火墙和 UDP 161 可达。

Docker Desktop 的 host 网络行为受平台设置影响，不能把 Linux 的多地址布局直接照搬到所有主机。建议先用单 IP 多端口完成开发联调，再在实际测试拓扑中验证独立 IP。

## Docker 离线镜像包

Release 容器任务会从已发布的多架构 manifest 分别按 amd64 / arm64 digest 拉取镜像，检查架构，再执行 `docker save`，生成两个 `snmpsim_VERSION_docker_linux_ARCH.tar.gz` 和 `DOCKER_SHA256SUMS`。离线归档的镜像标签分别为 `snmpsim:VERSION-linux-amd64` 与 `snmpsim:VERSION-linux-arm64`，不依赖目标机登录 GHCR。

```sh
sha256sum -c DOCKER_SHA256SUMS --ignore-missing
docker load -i snmpsim_v0.1.0_docker_linux_amd64.tar.gz
docker image inspect snmpsim:v0.1.0-linux-amd64 --format '{{.Architecture}}'
docker run --rm snmpsim:v0.1.0-linux-amd64 version
```

按目标机器 CPU 架构选择镜像包。容器离线包与 Linux 原生二进制归档用途不同，文件名中 `docker_linux` 表示可用于 `docker load` 的镜像包。

## 本地构建

`Dockerfile` 使用固定 Go 1.27.5 构建器与 `CGO_ENABLED=0`，运行层为 scratch；不依赖系统 shell。管理页面嵌入二进制。多架构构建由构建机交叉编译完成，不需要在构建时执行目标架构程序：

```sh
docker build -t snmpsim:local .
docker run --rm snmpsim:local version
docker run --rm snmpsim:local validate -config /data/lab.json
docker buildx build --platform linux/amd64,linux/arm64 -t YOUR_REGISTRY/snmpsim:local --push .
```

本机没有 Docker 引擎时，可先构建原生二进制；仓库的 CI 会执行 Docker 构建、容器启动和 HTTP 健康检查。是否完成某次实际构建，应以对应 Actions 运行结果为准。

## GitHub Actions

`CI` 工作流在 main 推送、版本标签和 Pull Request 上执行：

- Linux、Windows 的 `go vet`、测试及编译。
- Linux 的 Go race detector。
- Linux amd64 容器构建、配置验证、实际启动、HTTP 健康检查及 Net-SNMP 客户端采集。

`Release` 工作流在 `v*` 标签触发，也可通过 workflow_dispatch 对已存在标签重跑：

1. 验证语义版本标签与检出的提交一致，执行 vet、测试和 race detector。
2. 交叉编译六个平台，将 Windows 打包成 ZIP，其余打包成 tar.gz，计算 SHA-256。
3. 创建 GitHub Release 并上传归档与 `SHA256SUMS`；重跑替换同名附件。
4. 构建并推送 `ghcr.io/tffinder/snmp-model-simulator` 的 linux/amd64 与 linux/arm64 manifest。
5. 实际运行 amd64 发布镜像，使用 Net-SNMP 验证七台设备、v1 walk、v2c bulk walk、64 位计数器及 Linux / Windows 主机资源；保存采集证据 artifact。
6. 按 manifest digest 导出两种架构的离线 Docker 镜像包、架构检查和校验和，并上传到同一 Release。

发布命令：

```sh
git tag v0.1.0
git push origin v0.1.0
gh run list --workflow release.yml
gh run watch RUN_ID
```

也可重跑现有版本：

```sh
gh workflow run release.yml -f tag=v0.1.0
```

Release 附件与 Docker 构建属于不同任务，附件发布成功后，容器任务仍可能在构建或失败；请同时检查整个工作流结果及镜像 manifest。标签发布前应完成代码审查与测试，修改已发布版本建议使用新的补丁版本。

## GHCR 首次公开

公开源码仓库与 GHCR 包的可见性独立。首次发布后，在 GitHub 账号的 Packages 页面打开 `snmp-model-simulator`，进入 Package settings，将包可见性设置为 Public。工作流使用仓库 `GITHUB_TOKEN` 推送，不需要向仓库存放个人访问令牌。

若镜像已经关联到另一个包或组织策略禁止 Actions 写包，需要先在包的 Manage Actions access 中授予当前仓库写权限。公开完成后，应从未登录 GHCR 的环境执行 `docker pull ghcr.io/tffinder/snmp-model-simulator:latest`，并核对同时提供 amd64 与 arm64。

参考 GitHub 官方的 [Container registry 文档](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry)。
