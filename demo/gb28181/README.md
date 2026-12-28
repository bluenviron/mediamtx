# GB28181 联调平台

这个独立 Go 模块负责 SIP 信令。MediaMTX 负责 PS/RTP 收流、按 SSRC 分流和转封装。两者通过 Control API 通信，MediaMTX 主程序不依赖 SIP 库。

## 无设备自测

在仓库根目录执行以下命令。需要 Go、Python 3 和带 libx264、AAC 编码器的 FFmpeg。

```sh
python3 demo/gb28181/smoke_test.py
```

脚本在临时目录编译并启动两个服务，使用回环地址和临时端口。模拟设备完成 Digest 注册、心跳、目录上报和两路实时点播，分别测试 UDP 和被动 TCP。每轮共用一个端口，发送不同颜色的 H.264 画面与 AAC 音频。脚本用 FFmpeg 解码 HTTP-FLV 和 HTTP-fMP4，并检查停一路不影响另一路、设备主动挂断、拒接回收和注销。成功后打印 `PASS udp` 和 `PASS tcp`，退出时关闭测试进程。

## 接入摄像机或 NVR

终端一在仓库根目录启动 MediaMTX。

```sh
go run . demo/gb28181/mediamtx.yml
```

终端二从仓库根目录进入 demo。把示例 IP 换成设备可达的本机网卡 IPv4 地址，密码与设备配置保持一致。

```sh
cd demo/gb28181
export GB28181_PASSWORD='replace-with-test-password'
go run . -ip 192.168.1.10
```

| 设备侧配置 | 默认值或示例 |
| --- | --- |
| SIP 服务器 ID | `34020000002000000001` |
| SIP 域 | `3402000000` |
| SIP 地址和端口 | `192.168.1.10:5060`，UDP |
| 设备 ID / 认证用户名 | `34020000001110000001`，20 位数字 |
| 测试通道 ID | `34020000001320000001`，使用设备实际通道 ID |
| 媒体接收端口 | `30000`，UDP 或 TCP，TCP 由设备发起连接 |

设备需要能访问 SIP 和媒体端口。示例把 Control API、播放和 demo 控制接口绑定在本机。demo 控制接口没有鉴权，只用于可信测试环境。未设置 `GB28181_PASSWORD` 时跳过注册鉴权。请勿向公网暴露测试服务。

用以下命令查询已注册设备，并通过 SIP MESSAGE 请求通道目录。目录结果异步返回，可再次查询设备列表。也可以直接使用已知通道 ID。

```sh
base=http://127.0.0.1:18080
device=34020000001110000001
channel=34020000001320000001
curl "$base/devices"
curl -X POST "$base/devices/$device/catalog"
curl "$base/devices"
```

发起点播，按需将 `tcp` 换成 `udp`。每次点播由平台生成符合本地域编码的 SSRC，调用 `POST /v3/gb28181/open` 获取监听端口和会话 ID，再用同一 SSRC 填写 INVITE 的 Subject 和 SDP 的 `y=`。请配合支持[临时收流接口](../../docs/3-publish/23-gb28181.md#temporary-receivers-through-the-control-api)的 MediaMTX Fusion 使用。同一通道重复点播返回 409。设备应返回并发送协商的 SSRC。

```sh
curl -X POST "$base/devices/$device/play/$channel?transport=tcp"
curl "$base/sessions"
path=gb/$device/$channel
curl "http://127.0.0.1:9997/v3/paths/get/$path"
```

点播接口返回 201 表示 SIP 会话已建立。看到 MediaMTX 路径的 `online` 为 `true` 后，可以任选一种方式播放。

```sh
ffplay -rtsp_transport tcp "rtsp://127.0.0.1:8554/$path"
ffplay "http://127.0.0.1:8080/$path.flv"
ffplay "http://127.0.0.1:8081/$path.mp4"
ffplay "http://127.0.0.1:8888/$path/index.m3u8"
```

PS 中的视频支持 H.264、H.265，音频支持 G.711A/U 或带 ADTS 头的 AAC。转封装保留原编码。G.711 可用 RTSP 收听，本项目的 HTTP-FLV 和 HTTP-fMP4 只接收 AAC 音频。遇到无声时可查看路径的 `tracks2`。

停止点播会发送 BYE，并使用流名和本次的会话 ID 调用 `POST /v3/gb28181/close`。最后一路删除后释放监听端口。

```sh
curl -X DELETE "$base/devices/$device/play/$channel"
```

## 其他参数和限制

- `-id`、`-realm`、`-sip-port`、`-http` 可修改平台 ID、域、SIP 端口和 HTTP 控制地址。用 `go run . -h` 查看全部参数。
- 分机部署时用 `-mtx` 指定 MediaMTX API 地址，`-media-bind` 指定 MediaMTX 所在机器的监听地址，`-media-ip` 指定设备可达的媒体 IP。API 开启 Basic 认证时可设置 `MTX_API_USER` 和 `MTX_API_PASS`。
- 默认 `-media-bind 0.0.0.0:30000`。使用 `127.0.0.1:0` 可在本机测试动态共享端口。UDP 和 TCP 各有独立的监听套接字。
- 会话和设备列表仅保存在内存中，注册过期、注销或正常退出会尝试释放相关会话。强制终止后，可通过 `GET /v3/gb28181/list` 检查临时会话，再按流名和会话 ID 关闭残留会话。
- 本示例只实现 SIP/UDP 实时点播联调，不含录像回放、云台控制、平台级联或生产级设备管理。设备注册、心跳和目录应使用相同的 SIP 源地址。

## 联调统计

SIP Demo 在本机提供独立的 JSON 和 Prometheus 接口。设备数按当前有效注册计算，会话数只包含已建立的点播。注册、注销、过期、心跳、目录消息、点播成功和失败计数从进程启动时累计。点播成功表示信令建立成功，实际媒体上线状态请查询 MediaMTX 的路径接口。

```sh
curl http://127.0.0.1:18080/stats
curl http://127.0.0.1:18080/metrics
curl http://127.0.0.1:9997/v3/stats
```

模拟测试还会同时打开独立端口和统一端口上的四个 HTTP 客户端，核对仪表盘、Control API 和 Prometheus 的连接与共享端口统计，并断开其中一路。测试使用临时本机端口。手动联调时可在 MediaMTX 配置中开启 `dashboard: true` 和 `metrics: true`，并将 `metricsAddress` 设为 `127.0.0.1:9998`。
