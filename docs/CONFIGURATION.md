# 配置与管理 API

首次部署与采集机联调请先阅读[中文使用手册](USER-GUIDE.md)。

配置使用 JSON。`serve -config PATH` 读取对应文件，`validate -config PATH` 执行同样的配置与模型检查。建议先复制 `examples/lab.json` 再编辑。

## 设备配置

```json
{
  "http": "127.0.0.1:8080",
  "devices": [
    {
      "id": "access-01",
      "name": "access-switch-01",
      "profile": "huawei-switch",
      "listen": "0.0.0.0:1161",
      "community": "public",
      "location": "Synthetic Lab / Rack A",
      "contact": "lab@example.invalid",
      "interfaces": 24,
      "speed_mbps": 1000,
      "traffic": {
        "pattern": "sine",
        "utilization": 0.25,
        "variation": 0.15,
        "seed": 1001
      },
      "cpu_percent": 22,
      "memory_mb": 8192,
      "disk_gb": 256,
      "latency_ms": 5,
      "jitter_ms": 3,
      "drop_rate": 0,
      "scenario": "normal",
      "disabled": false,
      "overrides": [
        {"oid": ".1.3.6.1.2.1.1.6.0", "type": "string", "value": "Synthetic Lab / Rack A"}
      ]
    }
  ]
}
```

| 字段 | 含义 |
| --- | --- |
| `http` | HTTP 管理监听地址；命令行 `-http` 可以覆盖 |
| `id` | 设备唯一标识，管理 API 使用此值 |
| `name` | 主机名及管理页面显示名称 |
| `profile` | `generic-switch` / `generic-router` / `cisco-switch` / `huawei-switch` / `h3c-switch` / `linux` / `windows` |
| `listen` | 本机 IP 和 UDP 端口，例如 `0.0.0.0:1161`；同一实例的 UDP 端口号必须唯一，不同 IP 或停用设备也不例外 |
| `community` | SNMP v1/v2c community |
| `interfaces` | 模拟接口数，最多 128 |
| `speed_mbps` | 每个接口的链路速率，单位 Mbit/s，最多 1,000,000 |
| `traffic.pattern` | `steady` 固定、`sine` 正弦、`burst` 突发、`diurnal` 周期变化 |
| `traffic.utilization` | 基础使用率，0～1；每个接口略有差异 |
| `traffic.variation` | 周期变化幅度，0～1 |
| `traffic.seed` | 流量模型种子 |
| `cpu_percent` | CPU 基准使用率，0～100；省略时为 25，显式 0 表示空闲 |
| `memory_mb` | 物理内存容量，最多 1,048,576 MiB |
| `disk_gb` | 磁盘容量，最多 1,048,576 GiB |
| `latency_ms` | 响应延迟基准，毫秒 |
| `jitter_ms` | 额外随机响应抖动范围，毫秒 |
| `drop_rate` | 丢弃请求概率，0～1；`0.1` 表示约 10% |
| `scenario` | 故障场景，见下表 |
| `disabled` | `true` 时不监听此设备的 SNMP 端口 |
| `walk_file` | 可选采样路径，相对配置文件目录解析 |
| `overrides` | 自定义 OID 值数组，相同 OID 覆盖内置模型 |

`ifSpeed` 的单位为 bit/s，超过 Counter32/Gauge32 表示范围时饱和；高速接口的链路速率从 `ifHighSpeed` 读取，单位 Mbit/s。累计流量使用 `ifInOctets` / `ifOutOctets` 及 `ifHCInOctets` / `ifHCOutOctets`，分别按 32 / 64 位计数器编码。管理 API 中 `in_bps` / `out_bps` 为设备所有接口合计 bit/s。

Cisco 模型按最大 2 GiB 的内存池提供 32 位字节数。将 `.1.3.6.1.4.1.9.9.48.1.1.1.5`（已用）及 `.1.3.6.1.4.1.9.9.48.1.1.1.6`（空闲）下各行分别求和，按 `已用 / (已用 + 空闲)` 计算整机占用率。默认 8 GiB 共 4 池，`memory-pressure` 时约 97%。

同一实例的自动生成 MAC 根据设备 ID 分配，和流量种子无关；若 ID 映射发生冲突，校验会提示改用其他 ID。显式覆盖 MAC OID 时由配置者保证唯一性。

## 场景

| 场景 ID | 预期测试用途 |
| --- | --- |
| `normal` | 正常动态数据 |
| `high-traffic` | 接口高使用率与带宽告警 |
| `cpu-spike` | CPU 高使用率告警 |
| `memory-pressure` | 主机或厂家内存高使用率告警 |
| `disk-full` | 主机存储占用告警 |
| `link-down` | 接口 operStatus 变化与接口断开 |
| `flapping` | 接口周期性上下线 |
| `device-down` | SNMP 请求无响应，验证超时和重试 |

设备关闭与 `device-down` 不同：关闭设备会释放 UDP 监听端口；`device-down` 保持模型实例并丢弃请求。切回 `normal` 恢复正常响应。模型不发出主动 Trap。

## 录入 OID

`overrides` 使用数字 OID，建议以 `.` 开头并包含标量末尾的 `.0` 或表格索引。示例：

```json
[
  {"oid":".1.3.6.1.2.1.1.1.0","type":"string","value":"Synthetic appliance"},
  {"oid":".1.3.6.1.2.1.1.2.0","type":"oid","value":".1.3.6.1.4.1.8072.3.2.10"},
  {"oid":".1.3.6.1.2.1.2.2.1.8.1","type":"integer","value":1},
  {"oid":".1.3.6.1.2.1.31.1.1.1.6.1","type":"counter64","value":"18446744073709551615"},
  {"oid":".1.3.6.1.2.1.2.2.1.6.1","type":"hex","value":"02 00 00 00 00 01"}
]
```

支持类型为 `integer`、`string`、`oid`、`ipaddress`、`counter32`、`counter64`、`gauge32`、`timeticks`、`hex`，导入器另可产生 `null`。64 位大整数请使用十进制字符串，避免其他 JSON 工具按浮点数转换时丢失精度。

录入原始采样：

```text
.1.3.6.1.2.1.1.1.0 = STRING: Synthetic Linux host
.1.3.6.1.2.1.1.2.0 = OID: .1.3.6.1.4.1.8072.3.2.10
.1.3.6.1.2.1.1.3.0 = Timeticks: (123456) 0:20:34.56
.1.3.6.1.2.1.2.2.1.8.1 = INTEGER: up(1)
.1.3.6.1.2.1.31.1.1.1.6.1 = Counter64: 1234567890123
.1.3.6.1.2.1.2.2.1.6.1 = Hex-STRING: 02 00 00 00 00 01
```

也支持 snmprec 数字类型标签 `2`、`4`、`4x`、`5`、`6`、`64`、`65`、`66`、`67`、`70`：

```text
1.3.6.1.2.1.1.1.0|4|Synthetic Linux host
1.3.6.1.2.1.2.2.1.6.1|4x|020000000001
```

符号 OID 需要先由 Net-SNMP 转为数字 OID，导出时使用 `-On`。无类型的空串 `OID = ""` 可直接导入；其他类型缺失、重复 OID、非法数值会报错；`No Such Object` / `No Such Instance` / 结束标记会跳过。导入器不根据采样猜测缺失 OID。

## 管理 API

完整配置要求显式提供 `devices` 数组。缺失或为 `null` 时拒绝写入；`[]` 表示主动清空。API 输入和保存的配置文件最大为 16 MiB，缩进超限时自动紧凑保存，仍超限则保留旧文件。`walk-import` 和管理 API 将 Counter64 输出为十进制字符串，读取也兼容原数字。

`GET /api/config` 返回 `ETag`。更新时建议原样传回 `If-Match`，包括双引号。若期间发生启停、切换场景或保存配置，服务器返回 HTTP 412，不应用旧草稿；重新读取并合并修改。未带该头的旧客户端仍按全量覆盖处理。

请求和响应采用 JSON。若配置 `SNMPSIM_API_TOKEN`，管理接口需要 `Authorization: Bearer TOKEN`；健康检查保持可用，便于部署探测。设备配置包含 community，导出文件应按测试配置管理。

| 方法与路径 | 用途 |
| --- | --- |
| `GET /api/health` | 健康状态、版本及设备数量 |
| `GET /api/profiles` | 内置模型 |
| `GET /api/scenarios` | 支持的场景 ID |
| `GET /api/devices` | 设备状态、请求统计及实时指标 |
| `GET /api/config` | 获取完整配置 |
| `PUT /api/config` | 应用完整配置 |
| `POST /api/devices/{id}/scenario` | 请求体 `{"scenario":"cpu-spike"}` |
| `POST /api/devices/{id}/state` | 请求体 `{"enabled":false}` |

```sh
curl -H 'Authorization: Bearer YOUR_TOKEN' http://127.0.0.1:8080/api/devices
curl -X POST -H 'Authorization: Bearer YOUR_TOKEN' \
  -H 'Content-Type: application/json' \
  -d '{"scenario":"high-traffic"}' \
  http://127.0.0.1:8080/api/devices/access-01/scenario
```

运行中通过 API 修改 `http` 地址会被拒绝；需要修改磁盘配置后重启进程，或通过启动参数 `-http` 覆盖。切换场景后，已被采集器缓存的旧样本需要等待下一轮采集才会更新。
