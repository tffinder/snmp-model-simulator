# SNMP 模拟器使用手册

适用版本：v0.1.1。面向使用 Linux 二进制或 Docker 部署模拟器，并用采集机执行 SNMP 采集的开发和测试人员。

[返回首页](../README.md) · [版本下载](https://github.com/tffinder/snmp-model-simulator/releases/tag/v0.1.1) · [配置字段与 API](CONFIGURATION.md) · [部署与发布](DEPLOYMENT.md)

需要离线阅读时，可从同一 Release 下载 `snmpsim_v0.1.1_docs.zip`，其中包含本手册、配置/API 文档及部署示例。二进制归档也内含文档和示例。

## 目录

1. [先了解部署方式](#1-先了解部署方式)
2. [Docker 在线部署：最快开始](#2-docker-在线部署最快开始)
3. [Docker 离线部署](#3-docker-离线部署)
4. [Linux 二进制部署](#4-linux-二进制部署)
5. [打开管理页面](#5-打开管理页面)
6. [让采集机采集数据](#6-让采集机采集数据)
7. [使用管理页面](#7-使用管理页面)
8. [测试告警与故障恢复](#8-测试告警与故障恢复)
9. [批量创建设备](#9-批量创建设备)
10. [自定义设备和真实设备采样](#10-自定义设备和真实设备采样)
11. [配置持久化、备份与升级](#11-配置持久化备份与升级)
12. [Linux 后台服务](#12-linux-后台服务)
13. [常用管理 API](#13-常用管理-api)
14. [常见问题](#14-常见问题)
15. [能力边界与验收](#15-能力边界与验收)

## 1. 先了解部署方式

模拟器部署在一台 Linux 主机上，采集机通过网络访问这台主机的 UDP 端口。一台设备独占一个 UDP 端口号（包括已停用的设备）；默认七台设备共用模拟器主机的 IP，分别使用 1161～1167 端口。

例如：模拟器主机为 `192.0.2.10`，Linux 模拟设备的采集目标就是 `192.0.2.10:1166`。本文所有 `192.0.2.10` 都是文档示例，使用时替换成你的服务器真实 IP。`0.0.0.0` 表示监听所有本机 IPv4 地址，不能填成采集目标。

| 服务 | 默认地址或端口 | 用途 |
| --- | --- | --- |
| Web / 管理 API | 主机本地 TCP 8080 | 增删设备、查看指标、设置故障 |
| SNMP | UDP 1161～1167 | 提供模拟设备数据给采集机 |
| SNMP community | `public` | 默认七台设备的读取凭据 |
| SNMP 版本 | v1 / v2c | 推荐采集机使用 v2c |

选择 Docker 或二进制中的一种启动方式即可。同一主机上若同时启动两套实例，应给它们分配不同的 HTTP 和 SNMP 端口。

## 2. Docker 在线部署：最快开始

前提：Linux 主机已经能运行 Docker。镜像同时提供 `linux/amd64` 和 `linux/arm64`，Docker 会根据主机架构选择。

```bash
docker pull ghcr.io/tffinder/snmp-model-simulator:v0.1.1

docker run -d \
  --name snmpsim \
  --restart unless-stopped \
  -p 127.0.0.1:8080:8080/tcp \
  -p 1161-1167:1161-1167/udp \
  -v snmpsim-data:/data \
  ghcr.io/tffinder/snmp-model-simulator:v0.1.1
```

检查启动结果：

```bash
docker ps --filter name=snmpsim
docker logs --tail 30 snmpsim
curl -fsS http://127.0.0.1:8080/api/health
```

健康接口应返回类似结果，JSON 字段顺序可能不同：

```json
{
  "status": "ok",
  "version": "v0.1.1",
  "devices": 7,
  "running": 7
}
```

看到日志中的 `SNMP simulator ... ready`，且健康接口返回 `status: ok`，表示服务已经启动。健康接口成功不代表采集机到 UDP 端口的网络已经打通，继续按第 6 节执行 `snmpwalk`。

配置保存在 Docker 命名卷 `snmpsim-data`，停止和重启容器会保留设备定义：

```bash
docker restart snmpsim
docker stop snmpsim
docker start snmpsim
```

### 使用 Compose

仓库提供不需要源码构建的 [examples/compose.release.yaml](../examples/compose.release.yaml)。将该文件保存到 Linux 主机，在所在目录运行：

```bash
docker compose -f compose.release.yaml up -d
docker compose -f compose.release.yaml logs --tail 30
```

若从仓库根目录运行，文件路径改为 `examples/compose.release.yaml`。Compose 会给卷名加项目名前缀；它和前面的 `docker run -v snmpsim-data:/data` 默认不共用同一个卷。不要同时启动两个占用相同主机端口的实例。

## 3. Docker 离线部署

在能联网的电脑从 [v0.1.1 Release](https://github.com/tffinder/snmp-model-simulator/releases/tag/v0.1.1) 下载对应架构的镜像包及 `DOCKER_SHA256SUMS`，再复制到 Linux 服务器。

| `uname -m` 输出 | 下载文件 | 导入后镜像名 |
| --- | --- | --- |
| `x86_64` | `snmpsim_v0.1.1_docker_linux_amd64.tar.gz` | `snmpsim:v0.1.1-linux-amd64` |
| `aarch64` / `arm64` | `snmpsim_v0.1.1_docker_linux_arm64.tar.gz` | `snmpsim:v0.1.1-linux-arm64` |

以 amd64 为例，进入文件所在目录执行：

```bash
sha256sum -c DOCKER_SHA256SUMS --ignore-missing
docker load -i snmpsim_v0.1.1_docker_linux_amd64.tar.gz
docker run --rm snmpsim:v0.1.1-linux-amd64 version

docker run -d \
  --name snmpsim \
  --restart unless-stopped \
  -p 127.0.0.1:8080:8080/tcp \
  -p 1161-1167:1161-1167/udp \
  -v snmpsim-data:/data \
  snmpsim:v0.1.1-linux-amd64
```

校验输出中，你下载的镜像包应显示 `OK`。ARM 主机把文件名与镜像名中的 `amd64` 替换为 `arm64`。文件名只有 `linux_amd64`、没有 `docker_linux_amd64` 的归档是原生二进制包，不能交给 `docker load`。

## 4. Linux 二进制部署

二进制包无需安装 Go 或 Node.js。下面的命令自动识别 amd64 / arm64，并下载固定的 v0.1.1 版本：

```bash
mkdir -p "$HOME/snmpsim"
cd "$HOME/snmpsim"

case "$(uname -m)" in
  x86_64) SIM_ARCH=amd64 ;;
  aarch64|arm64) SIM_ARCH=arm64 ;;
  *) echo '当前发布包只提供 Linux amd64 / arm64'; exit 1 ;;
esac

SIM_VERSION=v0.1.1
curl -fLO "https://github.com/tffinder/snmp-model-simulator/releases/download/$SIM_VERSION/snmpsim_${SIM_VERSION}_linux_${SIM_ARCH}.tar.gz"
curl -fLO "https://github.com/tffinder/snmp-model-simulator/releases/download/$SIM_VERSION/SHA256SUMS"
sha256sum -c SHA256SUMS --ignore-missing
tar -xzf "snmpsim_${SIM_VERSION}_linux_${SIM_ARCH}.tar.gz"
chmod +x snmpsim

./snmpsim version
cp examples/lab.json lab.json
./snmpsim validate -config lab.json
./snmpsim serve -config lab.json
```

最后一条命令以前台方式运行。保持终端开启；按 `Ctrl+C` 停止。另开终端执行健康检查与采集。离线 Linux 环境可以在其他电脑下载相同归档和校验文件后复制过来，从校验、解压步骤继续。

`-config lab.json` 指定可以持久保存的配置文件。直接运行 `./snmpsim serve` 也能体验默认七台设备，但页面改动只保存在内存，重启会恢复初始定义。

长期后台运行见第 12 节。

## 5. 打开管理页面

### 浏览器就在部署机上

打开 `http://127.0.0.1:8080`。管理页面可显示各设备状态、CPU、内存、磁盘、接口聚合流量和收到的 SNMP 请求数量。

### 浏览器在另一台电脑上

默认配置只向部署机本地开放管理页面。可以在自己的电脑上建立 SSH 隧道：

```bash
ssh -N -L 18080:127.0.0.1:8080 your-user@192.0.2.10
```

保持此 SSH 会话开启，在自己电脑浏览器打开 `http://127.0.0.1:18080`。这只转发管理页面；采集机仍然使用服务器真实 IP 与 UDP 1161～1167 采集。

### 需要直接开放到测试局域网

二进制启动时同时设置管理令牌和监听地址：

```bash
export SNMPSIM_API_TOKEN='replace-with-your-long-random-lab-token'
./snmpsim serve -config lab.json -http 0.0.0.0:8080
```

Docker 则在创建容器时传入 `-e SNMPSIM_API_TOKEN=...`，并把 HTTP 映射由 `-p 127.0.0.1:8080:8080/tcp` 改为 `-p 8080:8080/tcp`。这会让主机网络上的其他电脑能够连接管理端口；按测试网络范围设置访问控制。

页面出现认证提示时，点击右上角“访问令牌”，输入和启动环境一致的值。管理令牌和 SNMP community 是两项独立配置。

## 6. 让采集机采集数据

### 默认设备对应关系

采集目标 IP 均填写模拟器服务器真实 IP。默认配置中的映射如下：

| 设备 ID | 设备类型 | Profile | UDP 端口 |
| --- | --- | --- | --- |
| `device-0001` | 通用交换机 | `generic-switch` | 1161 |
| `device-0002` | 通用路由器 | `generic-router` | 1162 |
| `device-0003` | Cisco 风格交换机 | `cisco-switch` | 1163 |
| `device-0004` | Huawei 风格交换机 | `huawei-switch` | 1164 |
| `device-0005` | H3C 风格交换机 | `h3c-switch` | 1165 |
| `device-0006` | Linux 主机 | `linux` | 1166 |
| `device-0007` | Windows 主机 | `windows` | 1167 |

### 用 snmpwalk 验证

采集机需要 Net-SNMP 客户端。Debian / Ubuntu 可安装：

```bash
sudo apt-get update
sudo apt-get install -y snmp
```

先读取设备身份，再采集资源与接口：

```bash
# Linux 主机：设备描述、型号标识、运行时间、名称
snmpwalk -v2c -c public -On -t 2 -r 1 udp:192.0.2.10:1166 .1.3.6.1.2.1.1

# Linux 主机：CPU 各核使用率
snmpwalk -v2c -c public -On udp:192.0.2.10:1166 .1.3.6.1.2.1.25.3.3.1.2

# Windows 主机：内存与磁盘存储表
snmpwalk -v2c -c public -On udp:192.0.2.10:1167 .1.3.6.1.2.1.25.2.3.1

# 交换机：64 位入站流量累计值
snmpbulkwalk -v2c -c public -On udp:192.0.2.10:1161 .1.3.6.1.2.1.31.1.1.1.6

# SNMP v1 兼容性
snmpwalk -v1 -c public -On udp:192.0.2.10:1161 .1.3.6.1.2.1.1
```

Linux 的设备描述应包含 `Linux` 和 `synthetic`；接口累计值应以 `Counter64:` 类型返回。IP、名称、具体计数和时间会随配置、运行时间变化。

### 在 NMEP 或其他采集器中填写

| 采集参数 | 示例值 |
| --- | --- |
| 协议 | SNMP |
| 版本 | v2c |
| 目标 IP | `192.0.2.10`，替换为实际服务器 IP |
| UDP 端口 | Linux 填 1166，Windows 填 1167，其他见上表 |
| Community | `public`，或设备自行配置的值 |
| 超时 / 重试 | 首次验证可用 2 秒 / 1 次 |
| 采样间隔 | 首次联调可用 15～30 秒，按采集器需要调整 |

同一 IP 的不同端口代表不同设备。如果采集器只能把 IP 作为唯一设备键，或只能使用 UDP 161，需要按后面的“独立 IP / UDP 161”方式部署。

### 常用 OID

| 指标 | 数值 OID | 说明 |
| --- | --- | --- |
| 设备描述 | `.1.3.6.1.2.1.1.1.0` | `sysDescr.0` |
| 型号标识 | `.1.3.6.1.2.1.1.2.0` | `sysObjectID.0` |
| 运行时间 | `.1.3.6.1.2.1.1.3.0` | TimeTicks，单位 1/100 秒 |
| 设备名称 | `.1.3.6.1.2.1.1.5.0` | `sysName.0` |
| 接口名称 | `.1.3.6.1.2.1.31.1.1.1.1` | 表，继续带接口索引 |
| 接口运行状态 | `.1.3.6.1.2.1.2.2.1.8` | `1=up`、`2=down` |
| 64 位入站字节 | `.1.3.6.1.2.1.31.1.1.1.6` | Counter64，v2c 使用 |
| 64 位出站字节 | `.1.3.6.1.2.1.31.1.1.1.10` | Counter64，v2c 使用 |
| 接口标称速率 | `.1.3.6.1.2.1.31.1.1.1.15` | `ifHighSpeed`，单位 Mbit/s |
| 主机 CPU | `.1.3.6.1.2.1.25.3.3.1.2` | Linux / Windows，各核百分比 |
| 主机存储表 | `.1.3.6.1.2.1.25.2.3.1` | Linux / Windows，内存和磁盘 |
| Linux 内存信息 | `.1.3.6.1.4.1.2021.4` | UCD-SNMP 子集 |

表格 OID 后需要索引，例如接口 1 的 64 位入站累计值是 `.1.3.6.1.2.1.31.1.1.1.6.1`。主机存储表用 `hrStorageType` / `hrStorageDescr` 区分内存和磁盘；占用率按 `hrStorageUsed / hrStorageSize × 100%` 计算，容量字节数是 `hrStorageSize × hrStorageAllocationUnits`。

### 怎样看见“流量”

接口字节计数是累计值，需要至少两次样本：

```text
速率 bit/s = (本次累计字节 - 上次累计字节) × 8 / 两次采样间隔秒数
使用率 % = 速率 bit/s / 接口标称速率 bit/s × 100
```

例如相隔 10 秒增加 125,000,000 字节，速率就是 100,000,000 bit/s，即 100 Mbit/s。优先使用 Counter64；v1 不能读取 Counter64，应使用 32 位接口计数器并处理回绕。

管理页面显示的是设备全部接口的合计流量，采集器若查看单个接口，两个数不会相等。进程重启或设备配置重建可能让计数器重新开始，应根据运行时间变化丢弃跨重启的速率样本。

## 7. 使用管理页面

1. 打开“设备模拟”，确认七台示例设备正常。
2. 点击一台设备，右侧查看资源指标、接口数、流量趋势和累计请求数。
3. 在采集机执行一次 `snmpwalk`，观察该设备的“累计请求”增加，并查看页面顶部的“已响应”统计。
4. 点击“添加设备”，填写模型、名称、监听地址、community、接口数和速率。
5. 使用“停止模拟”停止监听；需要时再启动。
6. 在“配置与模型”查看、编辑、导入或导出完整 JSON 配置。

原生二进制新增的端口可立即监听；Docker 新增设备后，还需要确保该 UDP 端口已经通过 `-p .../udp` 映射到宿主机。若创建容器时只映射 1161～1167，新增 1168 设备会显示在页面，但外部采集机仍不能访问 1168。需要用包含新端口的参数重新创建容器，并继续挂载原数据卷。

如果修改尚未保存，切换页面会保留草稿。其他操作更新了配置时，保存会提示冲突；请先导出草稿，重新读取并合并修改，再保存。

页面导入 JSON 后，只会将内容载入编辑器，还需要点击“保存并应用”。页面或 API 保存成功会更新 `-config` 指定的文件。直接修改磁盘文件不会自动重新加载；应重启进程，或通过页面 / `PUT /api/config` 应用配置。HTTP 监听地址必须重启才能改。

## 8. 测试告警与故障恢复

选择设备，在右侧“故障场景注入”下拉框选择场景，点击“应用”。每台设备同时选择一个场景；换成其他场景会替代当前场景。

| 场景 | ID | 实际变化与测试用途 |
| --- | --- | --- |
| 正常运行 | `normal` | 恢复基准动态指标 |
| 高流量 | `high-traffic` | 提高接口使用率，验证带宽告警 |
| CPU 飙升 | `cpu-spike` | CPU 约 92%～98%，验证 CPU 告警 |
| 内存压力 | `memory-pressure` | 内存约 97%，使用主机或已实现的厂家内存 OID |
| 磁盘满 | `disk-full` | 磁盘约 99%，适用于 Linux / Windows 存储表 |
| 链路中断 | `link-down` | 第 1 个接口 down，其余接口保持运行 |
| 链路抖动 | `flapping` | 第 1 个接口按设备运行时间每 15 秒切换一次状态 |
| 设备离线 | `device-down` | 保留监听，丢弃 SNMP 请求，采集机应超时 |

建议先用 Linux 设备测试 CPU / 内存 / 磁盘，再用交换机测试流量和链路。`high-traffic` 将入站基准提高到约 92%，出站基准较低，并随 traffic.pattern 波动；不要假设两个方向都会超过 90%。确认采集器阈值、持续时间和采样间隔能覆盖故障变化。测试完成后切回 `normal`，等待后续采样与告警恢复规则生效。

也可以给设备增加响应异常参数：

```json
{
  "latency_ms": 800,
  "jitter_ms": 200,
  "drop_rate": 0.1
}
```

这是设备对象中的三个字段，不是完整配置。表示基准延迟 800 毫秒、随机抖动约 ±200 毫秒、约 10% 的请求被丢弃。切回 `normal` 不会清除这些独立字段；需要同时把它们改回 0 才能恢复无附加延迟和丢包。

## 9. 批量创建设备

### 二进制创建 100 台设备

先停止占用相同端口的旧实例，然后生成、检查并启动：

```bash
./snmpsim generate -count 100 -base-port 1161 -bind 0.0.0.0 -output fleet.json
./snmpsim validate -config fleet.json
./snmpsim serve -config fleet.json
```

生成器循环使用七类 profile，UDP 端口为 1161～1260。只生成 Linux 主机可增加 `-profile linux`：

```bash
./snmpsim generate -count 100 -profile linux -base-port 1161 -bind 0.0.0.0 -output linux-fleet.json
```

### Docker 创建另一套 100 台实验设备

下面使用独立卷、管理端口 8081 和 UDP 2161～2260，可与默认七台设备的实例并存：

```bash
docker run --rm \
  -v snmpsim-fleet-data:/data \
  ghcr.io/tffinder/snmp-model-simulator:v0.1.1 \
  generate -count 100 -base-port 2161 -bind 0.0.0.0 -output /data/fleet.json

docker run -d \
  --name snmpsim-fleet \
  --restart unless-stopped \
  -p 127.0.0.1:8081:8080/tcp \
  -p 2161-2260:2161-2260/udp \
  -v snmpsim-fleet-data:/data \
  ghcr.io/tffinder/snmp-model-simulator:v0.1.1 \
  serve -config /data/fleet.json -http 0.0.0.0:8080
```

第二个实例的健康接口为 `http://127.0.0.1:8081/api/health`。如需在远程电脑看此页面，把 SSH 隧道的远端端口改为 8081。

### 采集器要求独立 IP / UDP 161

同一实例不能重复使用端口号。采集器固定使用 161 时，可以在不同的宿主 IP 上将外部的 161 分别映射到容器内唯一的端口，例如 `-p 192.0.2.10:161:1161/udp -p 192.0.2.11:161:1162/udp`。先给宿主机配置这两个实际可用的地址。

只希望把第一台设备改为主机 UDP 161 时，可以把 Docker 的第一台映射改成 `-p 161:1161/udp`。它只提供一台设备的入口，不会把七台设备合并到一个端口。原生进程监听 161 时需要相应的低端口绑定权限。更多部署布局见 [DEPLOYMENT.md](DEPLOYMENT.md)。

## 10. 自定义设备和真实设备采样

### 自定义设备

查看 [完整配置字段](CONFIGURATION.md)，从 `examples/lab.json` 复制一个设备对象，调整：

- `id`：唯一设备标识，建议只用英文字母、数字和连字符。
- `profile`：七种 profile 之一。
- `listen`：已存在的本机 IP 与未占用 UDP 端口。
- `interfaces`：接口数，1～128。
- `speed_mbps`：每个接口的标称速率，例如 1000 表示 1 Gbit/s。
- `traffic.utilization`：0～1 的入站基准利用率，例如 0.25。
- `traffic.variation`：相对基准的波动系数，例如 0.15，不能写成百分数 15。
- `traffic.pattern`：`steady`、`sine`、`burst` 或 `diurnal`。

`steady` 为恒定负载；`sine` 为约 120 秒的正弦周期；`burst` 为约 60 秒一轮、其中约 10 秒高负载；`diurnal` 为约 24 小时周期。出站基准低于入站，接口相位由设备标识、seed 和接口索引决定。计数器随时间积累，增加采集次数不会额外增加业务字节数。

### 覆盖某个 OID

在设备对象中增加 `overrides`：

```json
[
  {
    "oid": ".1.3.6.1.2.1.1.6.0",
    "type": "string",
    "value": "测试机房 A"
  }
]
```

这段数组填入 `overrides` 字段，不要把它单独作为完整配置传给 `serve -config`。固定覆盖的 OID 不再随场景或内置模型变化；例如覆盖接口累计值后，该计数器会固定，采集器计算出的速率可能为 0。

### 导入真实设备采样

对获准采集的设备导出数字 OID，保留值类型：

```bash
snmpwalk -v2c -c YOUR_COMMUNITY -On udp:DEVICE_IP:161 .1.3.6.1 > device.walk
./snmpsim walk-import -input device.walk -output overrides.json
```

生成的 `overrides.json` 是数组，将其填入目标设备的 `overrides` 字段。也可以在设备对象中设置 `"walk_file": "device.walk"`，并将采样文件放在配置文件同一目录；`walk_file` 的相对路径从配置文件目录开始解析。Docker 中该文件也必须存在于容器内，例如 `/data/device.walk`。

导入器支持 `OID = TYPE: value`、无类型空字符串 `OID = ""` 及数值 `.snmprec` 格式。其他无类型或跨多行字符串需先整理；不要使用省略类型的 `-Oq` / `-Ov`。`walk-import` 将 Counter64 导出为十进制字符串，以便管理页面精确往返。

优先级依次为内置模型、walk 文件、显式 overrides，后者覆盖前者。采样中的计数器、运行时间等固定值也会覆盖动态模型；如需动态模拟，应删除这些固定覆盖项。

## 11. 配置持久化、备份与升级

### 配置保存规则

| 启动方式 | 页面与 API 修改保存到哪里 |
| --- | --- |
| `serve` 不指定 `-config` | 只存内存，重启不保留 |
| `serve -config lab.json` | 原配置文件 |
| 默认 Docker 命名卷 | 卷中的 `/data/lab.json` |

保存使用“同目录临时文件 + 替换原文件”。运行用户既需要配置文件写权限，也需要所在目录写权限。Docker 镜像使用 UID/GID `65532:65532`，挂载宿主目录时应把该目录和配置文件的读写权限交给这个 UID/GID。推荐先使用示例中的命名卷。

不要只把宿主机单个 `lab.json` 挂载成 `/data/lab.json`：替换挂载点可能失败。需要自定义挂载时应挂整个 `/data` 目录。scratch 镜像没有 shell，排查时使用 `docker logs`、`docker cp` 和程序自身命令。

Docker 默认通过 `-http 0.0.0.0:8080` 覆盖文件中的 HTTP 值。启动本身不写文件，但后续页面/API 保存可能把这个实际值一并写入。使用 API 备份后再 PUT 时，应保留当前 `GET /api/config` 返回的 `http`。

### 备份

可以从页面导出配置；Docker 默认实例也可以复制文件：

```bash
docker cp snmpsim:/data/lab.json ./lab-backup.json
```

如使用 `walk_file`，还需要备份所有采样文件。备份保存设备定义、community 和场景；历史流量曲线、请求统计、运行时间和累计计数器不持久保存。

### 升级

从 v0.1.0 升级前：用新版本执行 `snmpsim validate -config lab.json`。若各 IP 使用同一个端口号，先改为每台不同的端口，并更新采集机和 Docker 映射。自动生成的 MAC 会变化一次，后续仅更改流量种子时保持稳定。相同配置和相同采样内容的设备在其他设备启停或保存时继续累计计数；手动修改采样内容后请重新应用完整配置。

先备份，再拉取目标版本，停止并移除旧容器，用新镜像和原来的 `-v snmpsim-data:/data` 重新创建。保留同一个数据卷可继续使用已有配置；不要在保留数据的升级中删除卷。已有卷不会被新镜像中的示例配置覆盖。

二进制升级时停止进程、替换可执行文件，再使用原配置路径启动。升级或进程重启后，采集器应重新建立速率基线。

## 12. Linux 后台服务

安装路径示例：二进制 `/usr/local/bin/snmpsim`，可写数据目录 `/var/lib/snmpsim`。

在二进制解压目录执行：

```bash
sudo install -m 0755 snmpsim /usr/local/bin/snmpsim
id -u snmpsim >/dev/null 2>&1 || sudo useradd --system --user-group --home-dir /var/lib/snmpsim --shell /usr/sbin/nologin snmpsim
sudo install -d -o snmpsim -g snmpsim -m 0750 /var/lib/snmpsim
sudo install -o snmpsim -g snmpsim -m 0600 lab.json /var/lib/snmpsim/lab.json
```

最后一条会安装指定配置。已有运行环境应使用要保留的配置文件，避免覆盖原来的设备定义。

从仓库复制 [examples/snmpsim.service](../examples/snmpsim.service) 到 `/etc/systemd/system/snmpsim.service`，或创建内容相同的文件：

```ini
[Unit]
Description=SNMP Model Simulator
After=network.target

[Service]
User=snmpsim
Group=snmpsim
WorkingDirectory=/var/lib/snmpsim
EnvironmentFile=-/etc/snmpsim.env
ExecStart=/usr/local/bin/snmpsim serve -config /var/lib/snmpsim/lab.json -http 127.0.0.1:8080
Restart=on-failure
RestartSec=3
UMask=0077
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=/var/lib/snmpsim

[Install]
WantedBy=multi-user.target
```

先停止前台运行的同端口实例，再执行：

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now snmpsim
sudo systemctl status snmpsim --no-pager
sudo journalctl -u snmpsim -n 50 --no-pager
```

停止使用 `sudo systemctl stop snmpsim`，修改配置后使用 `sudo systemctl restart snmpsim`。此示例使用高位 UDP 端口，不包含原生绑定 UDP 161 所需的额外权限。

## 13. 常用管理 API

示例在部署机本地执行。未配置管理令牌时可以省略 Authorization 请求头；配置了令牌时，先把环境变量设成实际值。

```bash
export SNMPSIM_API_TOKEN='replace-with-your-long-random-lab-token'

# 设备状态
curl -fsS -H "Authorization: Bearer $SNMPSIM_API_TOKEN" \
  http://127.0.0.1:8080/api/devices

# 默认 Linux 设备 CPU 飙升
curl -fsS -X POST \
  -H "Authorization: Bearer $SNMPSIM_API_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"scenario":"cpu-spike"}' \
  http://127.0.0.1:8080/api/devices/device-0006/scenario

# 恢复默认 Linux 设备正常场景
curl -fsS -X POST \
  -H "Authorization: Bearer $SNMPSIM_API_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"scenario":"normal"}' \
  http://127.0.0.1:8080/api/devices/device-0006/scenario

# 导出配置并保存版本号
curl -fsS -D config-headers.txt -H "Authorization: Bearer $SNMPSIM_API_TOKEN" \
  http://127.0.0.1:8080/api/config -o current-config.json

# 修改 current-config.json 后应用完整配置；HTTP 412 表示版本已过期
etag=$(awk 'tolower($1)=="etag:" {gsub(/\r/,"",$2);print $2}' config-headers.txt)
test -n "$etag" && curl -fsS -X PUT \
  -H "If-Match: $etag" \
  -H "Authorization: Bearer $SNMPSIM_API_TOKEN" \
  -H 'Content-Type: application/json' \
  --data-binary @current-config.json \
  http://127.0.0.1:8080/api/config
```

完整配置必须含有 `devices` 数组，`[]` 会清空所有设备。PUT 会替换整份设备列表，不能只提交单个设备或几个字段。保留当前 `http` 值；更改 HTTP 地址需要重启。故障场景请求成功返回 `"ok": true` 后，等待采集机下一轮采集即可观察变化。完整端点说明见 [CONFIGURATION.md](CONFIGURATION.md)。

## 14. 常见问题

| 现象 | 检查方法 |
| --- | --- |
| 其他电脑打不开管理页面 | 默认只监听/映射到 127.0.0.1；使用第 5 节 SSH 隧道，或显式开放管理地址 |
| HTTP 健康正常，但 snmpwalk 超时 | 核对真实 IP、UDP 端口、community、v2c；检查主机防火墙、上游 ACL 和 Docker 的 `/udp` 映射 |
| 新增设备后页面正常，外部无法采集 | 新端口是否已映射到宿主机；页面不会自动修改 Docker 端口参数 |
| 页面中请求数一直为 0 | 请求未到对应监听端口，先检查目标与网络；TCP 端口探测不能证明 SNMP UDP 可用 |
| 请求数增加但不响应 | 检查 community、设备是否处于 device-down、drop_rate、响应延迟和协议版本 |
| 地址已占用 / address already in use | 检查是否已有模拟器、snmpd 或容器占用端口；用 `ss -lunp` 查看 UDP 监听 |
| cannot assign requested address | listen 使用了本机不存在的 IP；先配置该地址，或使用 0.0.0.0 |
| 保存配置 permission denied | 运行用户对配置目录和文件均需权限；Docker 检查 UID 65532 和整目录挂载 |
| 保存配置出现 resource busy / rename 错误 | 是否只挂载了单个配置文件；改为挂整个 /data 目录 |
| 重启后设备丢失 | 原生是否指定 -config；Docker 是否使用同一数据卷；Compose 项目名是否改变 |
| CPU 场景未触发告警 | 使用 Linux/Windows 主机 CPU 或已实现的厂家 OID，检查阈值、采样间隔和持续时间 |
| CPU 恢复了但仍然超时 | normal 不清除 latency_ms、jitter_ms、drop_rate，也不会覆盖固定 OID 值 |
| 流量显示为 0 | 至少采样两次；检查是否停用、链路 down、utilization 为 0，或被固定 override 覆盖 |
| SNMPv1 取不到 Counter64 | 改用 v2c，或读取 32 位 ifInOctets / ifOutOctets |
| 主机模型没有所需厂家私有 OID | 内置为子集，可使用 overrides 或导入采样扩展；未知 OID 不会自动生成 |
| exec format error | amd64 / arm64 文件或镜像与主机架构不一致 |
| Docker 中没有 sh/bash | 镜像基于 scratch，没有 shell；使用 docker logs/cp 和 snmpsim 自身命令 |
| API 返回 401 | 页面“访问令牌”和 Authorization Bearer 值是否与启动环境一致 |
| API 报 HTTP 地址需重启 | PUT 中 http 与当前运行地址不同；从 GET /api/config 导出后再修改设备 |
| 导入时报 missing SNMP value type | 保留 -On 与类型标签；检查其他缺失类型的记录（空字符串已支持），按行号检查 |

本机抓包排查可在有 tcpdump 的 Linux 主机上使用 `sudo tcpdump -ni any udp portrange 1161-1167`，确认请求与响应是否经过。

## 15. 能力边界与验收

- SNMP v1 支持 GET / GETNEXT，v2c 另支持 GETBULK，只读；当前不支持 SNMPv3、SET、Trap 和 Inform。
- 厂家模型提供合成的设备身份及 CPU / 内存 OID 子集，不等同于某一真实型号的完整固件。
- 模拟流量通过接口计数器体现；标称 1 Gbit/s 不会让宿主机额外发送 1 Gbit/s 的业务报文。
- 进程可接受最多 10,000 台设备的配置，每台最多 128 个接口；这是输入限制，不是已经验证的容量或吞吐保证。
- 历史版本 v0.1.0 已在 GitHub Linux runner 上实际运行 amd64 容器，并通过七类设备的 Net-SNMP 采集。arm64 已构建并验证架构，尚未进行 ARM 主机原生运行验收。详见 [BUILD-VALIDATION.md](BUILD-VALIDATION.md)。

建议首次联调按顺序完成：默认七设备启动 → 采集机读取 system 表 → 接口两次采样计算速率 → Linux/Windows 资源指标 → 注入故障并恢复 → 再增加设备规模。
