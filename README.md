# SNMP Model Simulator

面向采集器开发和网管联调的 SNMP 设备模型工具。一台电脑即可模拟交换机、路由器、Linux 和 Windows 主机，采集机通过真实 UDP SNMP 请求执行 `snmpget`、`snmpwalk` 和 `snmpbulkwalk`。内置 Web 控制台，单个 Go 二进制即可运行。

它生成符合模型的 SNMP 响应和随时间变化的接口计数器，适合验证设备发现、指标采集、速率计算、阈值告警、超时和重试。模拟的 1 Gbit/s 接口负载通过计数器体现；本工具不会额外发送 1 Gbit/s 的业务报文。

[使用手册](docs/USER-GUIDE.md) · [公开源码](https://github.com/tffinder/snmp-model-simulator) · [下载二进制](https://github.com/tffinder/snmp-model-simulator/releases) · [构建状态](https://github.com/tffinder/snmp-model-simulator/actions) · [配置与 API](docs/CONFIGURATION.md) · [部署与发布](docs/DEPLOYMENT.md)

第一次使用请从 **[中文使用手册](docs/USER-GUIDE.md)** 开始：包含 Docker 在线/离线部署、Linux 下载与后台服务、远程打开管理页面、采集机参数、常用 OID、故障注入、批量设备、持久化和排错。仅使用发布镜像时，可直接采用 [独立 Compose 示例](examples/compose.release.yaml)。

## 能力

| 项目 | 支持内容 |
| --- | --- |
| SNMP 协议 | v1 / v2c，UDP，GET / GETNEXT / GETBULK，只读 |
| 设备类型 | 通用交换机、通用路由器、Cisco / Huawei / H3C 交换机、Linux、Windows |
| 标准数据 | MIB-II system / interfaces、IF-MIB ifXTable、ENTITY-MIB、BRIDGE-MIB 子集 |
| 主机数据 | HOST-RESOURCES-MIB 的 CPU、内存、存储及固定进程示例；Linux 另有 UCD-SNMP-MIB 子集 |
| 厂家数据 | Cisco / Huawei / H3C 的设备身份及部分 CPU、内存 OID |
| 动态流量 | steady / sine / burst / diurnal；Counter32 / Counter64 与接口速率 |
| 故障注入 | 高流量、CPU 高、内存高、磁盘满、接口断开、接口抖动、设备不响应；延迟、抖动、丢包 |
| 批量设备 | 每台设备独立监听地址、UDP 端口、community、接口数和流量模型 |
| 自定义模型 | JSON OID overrides；导入数字 OID 的 snmpwalk / snmprec 数据 |
| 交付 | Linux amd64 / arm64 二进制、Docker 镜像及可 `docker load` 的离线镜像包；另附 Windows / macOS 构建 |

厂家模型是为采集测试提供的合成数据子集，不能替代真实固件的完整 MIB。当前版本不支持 SNMPv3、SET、Trap、Inform 或业务报文吞吐测试。

## 五分钟启动

Linux 部署从 Release 下载 `linux_amd64.tar.gz` 或 `linux_arm64.tar.gz` 归档并解压：

```sh
chmod +x snmpsim
./snmpsim serve -config examples/lab.json
```

Windows PowerShell：

```powershell
.\snmpsim.exe serve -config .\examples\lab.json
```

在本机访问 `http://127.0.0.1:8080`。示例配置包含七类设备，使用 UDP 1161～1167，community 为 `public`。具体设备名称和端口以页面及 `examples/lab.json` 为准。停止后重启相同配置可以恢复设备定义；运行时计数器与启动时间会重新开始。

有 Net-SNMP 客户端的采集机可以直接验证：

```sh
# 将 192.0.2.10 换为运行模拟器的真实可达地址。
snmpget -v2c -c public -On udp:192.0.2.10:1161 .1.3.6.1.2.1.1.1.0
snmpwalk -v2c -c public -On udp:192.0.2.10:1161 .1.3.6.1.2.1
snmpbulkwalk -v2c -c public -On udp:192.0.2.10:1161 .1.3.6.1.2.1.31
snmpwalk -v1 -c public -On udp:192.0.2.10:1161 .1.3.6.1.2.1.1
```

跨机器采集时，需要允许对应 UDP 端口入站。SNMP 目标地址填写模拟器主机的地址，端口填写对应设备端口；`127.0.0.1` 仅适用于采集器和模拟器在同一主机的情况。

## Docker

从本目录启动：

```sh
docker compose up -d
docker compose logs -f
```

Compose 使用已公开的 GHCR 镜像；希望构建当前源码时，执行 `docker compose up -d --build`。仅部署已发布版本时，可使用 [compose.release.yaml](examples/compose.release.yaml)。默认映射 UDP 1161～1167，管理页面仅映射到宿主机 `127.0.0.1:8080`，配置保存在 `snmpsim-data` 命名卷。数据卷首次创建时从镜像初始化示例配置；升级镜像会保留已有卷中的配置。

也可以直接运行镜像：

```sh
docker run -d --name snmpsim \
  -p 127.0.0.1:8080:8080/tcp \
  -p 1161-1167:1161-1167/udp \
  -v snmpsim-data:/data \
  ghcr.io/tffinder/snmp-model-simulator:latest
```

需要所有设备都使用 UDP 161 时，可为设备配置不同的本地 IP，并提前在宿主机建立这些地址。地址和路由由操作系统、容器网络或测试网络管理，本程序只监听已有地址。Docker 的常规端口映射适合同一地址的多个端口；Linux 大规模独立 IP 测试可使用已规划的 host / macvlan 网络，见[部署文档](docs/DEPLOYMENT.md)。

### Docker 离线导入

Release 另提供 `snmpsim_v0.1.0_docker_linux_amd64.tar.gz` 和 `snmpsim_v0.1.0_docker_linux_arm64.tar.gz`，可在无法连接 GHCR 的 Linux 环境中使用。选择与主机架构相符的镜像包，核对 `DOCKER_SHA256SUMS` 后导入：

```sh
docker load -i snmpsim_v0.1.0_docker_linux_amd64.tar.gz
docker run -d --name snmpsim \
  -p 127.0.0.1:8080:8080/tcp -p 1161-1167:1161-1167/udp \
  -v snmpsim-data:/data snmpsim:v0.1.0-linux-amd64
```

arm64 包导入后的标签为 `snmpsim:v0.1.0-linux-arm64`。离线镜像包使用 `docker save` 格式，二进制 tar.gz 归档不能用于 `docker load`。

## 批量生成实验室

```sh
./snmpsim profiles
./snmpsim generate -count 100 -base-port 1161 -bind 0.0.0.0 -output fleet.json
./snmpsim validate -config fleet.json
./snmpsim serve -config fleet.json
```

这会生成 100 个独立 UDP 端口的设备配置。容器部署时，记得同步扩大宿主机 UDP 映射范围，例如 `1161-1260:1161-1260/udp`。生成配置不代表已验证对应规模的性能；实际吞吐取决于设备数、每台接口数、OID 数量、采集频率和主机资源。

## 自定义设备和复用真实采样

管理页面支持设备新增、启停、故障场景切换，以及完整 JSON 配置的导入、编辑和导出。配置文件的字段、限制和 OID 例子见[配置文档](docs/CONFIGURATION.md)。

如有获准采集的真实设备，可以导入其数字 OID 的采样：

```sh
snmpwalk -v2c -c YOUR_COMMUNITY -On udp:DEVICE_IP:161 .1.3.6.1 > device.walk
./snmpsim walk-import -input device.walk -output overrides.json
```

`overrides.json` 是 OID override 数组，将其写入目标设备的 `overrides` 字段；也可以在设备中设置 `walk_file` 指向原始采样文件。`walk_file` 相对配置文件目录解析，迁移配置时需要一起复制这些文件。采样必须保留类型，不能使用 `-Oq` / `-Ov`；支持格式及优先级见[配置文档](docs/CONFIGURATION.md)。采样中固定的计数器会保持固定值，要继续生成动态值时删除对应 override。

公开仓库前应使用合成示例；真实采样可能包含主机名、IP、位置和设备信息，应自行按测试需求处理后再分享。

## NMEP 或其他采集器接入

在采集器中为每台模拟设备创建 SNMP 目标：协议选择 SNMP v2c，IP 为模拟器主机的可达地址，端口为该设备配置的 UDP 端口，community 与设备一致。主机类型选 Linux / Windows 模型；网络设备类型选对应交换机或路由器模型。

先采集 `sysDescr.0`、`sysObjectID.0`、`sysName.0` 验证连通，再采集 `ifHCInOctets` / `ifHCOutOctets` 并用两次样本的差值计算速率。测试告警时在控制台切换 `high-traffic`、`cpu-spike`、`link-down` 或 `device-down`；恢复 `normal` 后观察告警清除。接口计数器是累计值，速率需要至少两次采样。

## 管理接口认证

默认 HTTP 监听本机回环地址。需要共享管理页面时，用 `-http` 显式修改监听地址，并设置 `SNMPSIM_API_TOKEN`：

```powershell
$env:SNMPSIM_API_TOKEN = 'replace-with-a-long-random-test-token'
.\snmpsim.exe serve -config .\examples\lab.json -http 0.0.0.0:8080
```

页面可输入此令牌；API 使用 `Authorization: Bearer ...`。远程管理可使用受控测试网络，或按[使用手册](docs/USER-GUIDE.md#5-打开管理页面)建立 SSH 隧道访问。此令牌用于管理 API，SNMP v1/v2c 使用每台设备配置的 community，两者互相独立。

## 从源码构建

仓库使用 Go 模块，开发及发布工作流使用 Go 1.27.5：

```sh
go test ./...
go vet ./...
CGO_ENABLED=0 go build -trimpath -o snmpsim ./cmd/snmpsim
```

Windows PowerShell 构建当前平台：

```powershell
$env:CGO_ENABLED = '0'
go build -trimpath -o snmpsim.exe ./cmd/snmpsim
```

批量生成六个平台的二进制归档及 `SHA256SUMS`：

```sh
bash scripts/build.sh v0.1.0
```

```powershell
pwsh -File scripts/build.ps1 -Version v0.1.0
```

结果位于 `dist`。Linux 构建脚本需要 `zip`、`tar` 和 `sha256sum`；PowerShell 脚本需要 PowerShell 7 和 `tar`。发布标签 `v*` 后，GitHub Actions 运行验证、发布六个平台的归档和校验和，并构建推送两种架构的容器。构建过程及 GHCR 首次公开设置见[部署文档](docs/DEPLOYMENT.md)。

## 许可

[MIT](LICENSE)。
