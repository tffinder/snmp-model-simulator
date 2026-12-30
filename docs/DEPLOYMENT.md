# 部署、构建与发布

直接使用已发布的 Linux 二进制或 Docker 镜像，请从[中文使用手册](USER-GUIDE.md)开始；本页补充部署布局、源码构建和发布流程。

交付以 Linux 二进制与 Linux Docker 镜像为主；Release 同时提供 amd64 和 arm64 架构，另附 Windows / macOS 开发用构建。

## 二进制部署

Release 归档提供 `linux`、`windows`、`darwin` 与 `amd64`、`arm64` 的六种组合，并附带示例配置、README 和 MIT 许可证。下载后应核对 `SHA256SUMS`：

```sh
sha256sum -c SHA256SUMS --ignore-missing
```

Windows PowerShell 可用 `Get-FileHash .\snmpsim_v0.1.1_windows_amd64.zip -Algorithm SHA256` 与校验文件比较。归档内的 `examples/lab.json` 可复制为独立实验配置；固定工作目录后运行 `snmpsim serve -config /path/to/lab.json`，便于服务管理和备份。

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

同一实例内，即使绑定不同 IP，各设备也要使用不同 UDP 端口号。只支持 UDP 161 的采集器可利用宿主 IP 映射：先在宿主机分配两个可用地址，再在 Docker 启动参数中使用 `-p 192.0.2.10:161:1161/udp -p 192.0.2.11:161:1162/udp`。容器内仍为 1161 和 1162，采集目标则是两个不同的宿主 IP。

## Docker 离线镜像包

Release 容器任务会从待验证的多架构 manifest 分别按 amd64 / arm64 digest 拉取镜像，检查架构，再执行 `docker save`，生成两个 `snmpsim_VERSION_docker_linux_ARCH.tar.gz` 和 `DOCKER_SHA256SUMS`。离线归档的镜像标签分别为 `snmpsim:VERSION-linux-amd64` 与 `snmpsim:VERSION-linux-arm64`，不依赖目标机登录 GHCR。

```sh
sha256sum -c DOCKER_SHA256SUMS --ignore-missing
docker load -i snmpsim_v0.1.1_docker_linux_amd64.tar.gz
docker image inspect snmpsim:v0.1.1-linux-amd64 --format '{{.Architecture}}'
docker run --rm snmpsim:v0.1.1-linux-amd64 version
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
3. 生成独立文档 ZIP，验证归档校验值和 Linux amd64 配置。发布前的 Linux 测试包含 100、500、1,000 台回环设备的两轮采集。
4. 以摘要推送两种架构的候选镜像，暂不更新正式标签。用 Net-SNMP 验证 amd64 容器的七类设备、v1 walk、v2c bulk walk、64 位计数器和主机资源。
5. 导出两种架构的离线 Docker 包，检查架构与校验和，并加载 amd64 包。
6. 在草稿中上传全部附件，再为已测试的镜像设置版本标签并公开 Release。只有最新稳定版本推进 latest；预发布版本不更新稳定标签。

发布命令：

```sh
git tag v0.1.1
git push origin v0.1.1
gh run list --workflow release.yml
gh run watch RUN_ID
```

也可对尚未正式发布的标签重跑：

```sh
gh workflow run release.yml -f tag=v0.1.1
```

重跑不会覆盖已公开的 Release。GitHub Release 与 GHCR 是两个独立服务，若最终发布步骤中断，请核对两边状态后再重跑。发布后的修改应使用新版本号。

## GHCR 首次公开

公开源码仓库与 GHCR 包的可见性独立。首次发布后，在 GitHub 账号的 Packages 页面打开 `snmp-model-simulator`，进入 Package settings，将包可见性设置为 Public。工作流使用仓库 `GITHUB_TOKEN` 推送，不需要向仓库存放个人访问令牌。

若镜像已经关联到另一个包或组织策略禁止 Actions 写包，需要先在包的 Manage Actions access 中授予当前仓库写权限。公开完成后，应从未登录 GHCR 的环境执行 `docker pull ghcr.io/tffinder/snmp-model-simulator:latest`，并核对同时提供 amd64 与 arm64。

参考 GitHub 官方的 [Container registry 文档](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry)。
