<h1 align="center">
  <a href="https://mediamtx.org">
    <img src="logo.png" alt="MediaMTX">
  </a>

  <br>
  <br>

[![Website](https://img.shields.io/badge/website-mediamtx.org-1c94b5)](https://mediamtx.org)
[![Test](https://github.com/bluenviron/mediamtx/actions/workflows/test.yml/badge.svg?branch=main)](https://github.com/bluenviron/mediamtx/actions/workflows/test.yml?query=branch%3Amain)
[![Lint](https://github.com/bluenviron/mediamtx/actions/workflows/lint.yml/badge.svg?branch=main)](https://github.com/bluenviron/mediamtx/actions/workflows/lint.yml?query=branch%3Amain)
[![CodeCov](https://codecov.io/gh/bluenviron/mediamtx/branch/main/graph/badge.svg)](https://app.codecov.io/gh/bluenviron/mediamtx/tree/main)
[![Release](https://img.shields.io/github/v/release/bluenviron/mediamtx)](https://github.com/bluenviron/mediamtx/releases)

</h1>

<br>

_MediaMTX_ is a ready-to-use and zero-dependency live media server and media proxy that allows to publish, read, proxy, record and playback real-time video and audio streams. It has been conceived as a "media router" that routes media streams from one end to the other, with a focus on efficiency and portability.

<div align="center">

| [Install](https://mediamtx.org/docs/kickoff/install) | [Documentation](https://mediamtx.org/docs/kickoff/introduction) |
| ---------------------------------------------------- | --------------------------------------------------------------- |

</div>

## HTTP-FLV playback in this fork

Build this fork from source with the Go version specified in [go.mod](go.mod), Node.js 22.12+ and npm. The frontend is compiled during `go generate` and embedded in the binary. Running MediaMTX does not require Node.js. HTTP-FLV is disabled by default and runs independently of HLS and RTMP.

```sh
go generate ./...
go build -o ./tmp/mediamtx .
MTX_HTTPFLV=true MTX_HTTPFLVADDRESS=127.0.0.1:8080 ./tmp/mediamtx mediamtx.yml
```

To enable it permanently, edit the existing settings in [mediamtx.yml](mediamtx.yml).

```yaml
httpFLV: true
httpFLVAddress: 127.0.0.1:8080
```

Publish a stream to `live/cam` from a second terminal, or use any existing MediaMTX path.

```sh
ffmpeg -re -stream_loop -1 -i input.mp4 -c:v libx264 -g 50 -c:a aac -f flv rtmp://127.0.0.1/live/cam
```

Read it with FFplay or a browser player such as mpegts.js in live FLV mode.

```sh
ffplay http://127.0.0.1:8080/live/cam.flv
```

- `GET /<path>.flv` streams the first H.264 track and the first AAC (MPEG4Audio) track without transcoding. Video-only and audio-only streams work. Video playback starts at the next keyframe. Other tracks are skipped. A stream with no compatible tracks returns HTTP 415.
- The listener uses the existing `read` permission, HTTP Basic or Bearer credentials, and `runOnRead` / `runOnUnread` hooks. External authentication receives protocol `httpflv`. Path readers appear as `httpFlvConn`.
- For remote access, set `httpFLVAddress` to the desired interface (`:8080` listens on all interfaces). Configure read permissions and HTTPS with `httpFLVEncryption`, `httpFLVServerCert` and `httpFLVServerKey`. Set `httpFLVAllowOrigins` for browser clients and `httpFLVTrustedProxies` for trusted reverse proxies. Disable proxy response buffering for live playback.

## HTTP-fMP4 live playback in this fork

Build as above, enable the listener, then publish to `live/cam` from a second terminal.

```sh
MTX_HTTPFMP4=true MTX_HTTPFMP4ADDRESS=127.0.0.1:8081 ./tmp/mediamtx mediamtx.yml
```

```sh
ffplay http://127.0.0.1:8081/live/cam.mp4
```

- `GET /<path>.mp4` returns one continuous HTTP response containing an initialization segment and successive fragmented MP4 media segments. No recording, HLS playlist or transcoding is required. Seeking and byte ranges are unavailable.
- Video starts at the next random access frame. The server selects the first H.264 track, falling back to H.265, plus the first AAC track if present. Audio-only and video-only streams work. Unsupported tracks are skipped. A stream with no compatible tracks returns HTTP 415.
- The listener uses the same `read` permissions, Basic or Bearer authentication and read hooks as HTTP-FLV. The external authentication protocol is `httpfmp4` and the reader type is `httpFmp4Conn`. For HTTPS, CORS and forwarded client addresses, see the `httpFMP4` settings in [mediamtx.yml](mediamtx.yml).
- The dashboard uses Media Source Extensions to play this response. Browser support depends on the codec, especially for H.265. For a single H.264 source shared with WebRTC, disable B-frames (for example, use `-bf 0` with FFmpeg).

## Optional unified HTTP live playback

By default, each protocol keeps its own listener. Set `httpLive: true` to add one playback-only HTTP entry point for enabled protocols. The example below keeps the individual HTTP listeners local.

```yaml
httpLive: true
httpLiveAddress: 127.0.0.1:8082
httpFLV: true
httpFLVAddress: 127.0.0.1:8080
httpFMP4: true
httpFMP4Address: 127.0.0.1:8081
hls: true
hlsAddress: 127.0.0.1:8888
webrtc: true
webrtcAddress: 127.0.0.1:8889
```

| Protocol      | Unified playback URL                            |
| ------------- | ----------------------------------------------- |
| HTTP-FLV      | `http://127.0.0.1:8082/flv/live/cam.flv`        |
| HTTP-fMP4     | `http://127.0.0.1:8082/fmp4/live/cam.mp4`       |
| HLS           | `http://127.0.0.1:8082/hls/live/cam/index.m3u8` |
| WebRTC player | `http://127.0.0.1:8082/webrtc/live/cam/`        |
| WHEP          | `http://127.0.0.1:8082/webrtc/live/cam/whep`    |

The unified listener preserves per-protocol authentication, CORS and trusted proxy settings. It excludes WHIP publishing, the dashboard, the Control API and recording playback. WebRTC media still requires ICE connectivity (UDP port 8189 by default). The dashboard uses unified addresses for copying when this listener is enabled.

For remote viewers, configure read permissions and expose only the desired listeners. Set `httpLiveAddress` to the desired interface and use `httpLiveEncryption`, `httpLiveServerCert` and `httpLiveServerKey` for HTTPS. Each listener needs its own free address. Disable response buffering on reverse proxies.

## Dashboard in this fork

After building as above, start the server and open [http://127.0.0.1:8088](http://127.0.0.1:8088). The dashboard is disabled by default and runs independently of the upstream Web UI and Control API.

```sh
MTX_DASHBOARD=true MTX_HTTPFLV=true MTX_HTTPFLVADDRESS=127.0.0.1:8080 ./tmp/mediamtx mediamtx.yml
```

For persistent settings, set `dashboard: true` in [mediamtx.yml](mediamtx.yml). The default `dashboardAddress` is `127.0.0.1:8088`.

- **Overview** shows online streams, readers, uptime, CPU (100% per core), Go heap and goroutines. The page refreshes every three seconds. Bandwidth is estimated from path byte counters. Up to 15 minutes of samples are kept in memory while the dashboard is open. Sampling starts over after 10 seconds without requests.
- **Streams** lets you search paths, inspect codecs and copy playback URLs. URLs use the browser hostname and configured listener ports. Adjust them for proxies or port mappings.
- **Preview** plays one or four available streams with HTTP-FLV, HTTP-fMP4, WebRTC or HLS. Enable the desired protocols in MediaMTX. Browser codec support varies. Previews count as readers.
- **Connections** lists publisher and reader IDs by path and protocol. The dashboard has no configuration or disconnect controls.

Access requires the `api` permission. Preview additionally requires `read` on the selected path. The default configuration grants anonymous API access from loopback. Before sharing the dashboard or putting it behind a local reverse proxy, remove that anonymous grant and restrict access to trusted users. The dashboard uses the direct peer address for authentication. For HTTPS, set `dashboardEncryption: true`, `dashboardServerCert` and `dashboardServerKey`.

To rebuild just the frontend, run `go generate ./internal/dashboard` followed by `go build -o ./tmp/mediamtx .`.

## Syncing with upstream MediaMTX

Rebuild this fork after syncing. The built-in `--upgrade` command targets official binaries, which lack these extensions.

Start on a clean fork branch with your local changes committed. The [sync script](scripts/sync-upstream.sh) adds the official `bluenviron/mediamtx` remote as `upstream` if missing, fetches its `main` branch without tags, and prepares a local merge for review. It leaves `origin` and the fork's commit history intact and never pushes.

```sh
git switch main
git pull --ff-only origin main
sh scripts/sync-upstream.sh
```

If already up to date, there is nothing to commit. Otherwise, resolve any conflicts and stage the resolved files with `git add`. Review the staged changes, regenerate assets and run the checks before committing. Use `git merge --abort` to cancel a pending merge.

```sh
git diff --cached --stat
go generate ./...
go test ./internal/servers/httpflv ./internal/servers/httpfmp4 ./internal/conf ./internal/auth
go test ./internal/dashboard
go test ./internal/core -run '^Test(HTTPFLV|HTTPFMP4|Dashboard)$'
go run ./internal/apidocsgen --check
git commit --no-edit
git push origin main
```

<h3>Features</h3>

- [Publish streams](https://mediamtx.org/docs/features/publish-and-read) to the server with Media-over-QUIC, SRT, WebRTC, RTSP, RTMP, HLS, MPEG-TS, RTP, using FFmpeg, GStreamer, OBS Studio, Python , Golang, Unity, Web browsers, Raspberry Pi Cameras and more.
- [Read streams](https://mediamtx.org/docs/features/publish-and-read) from the server with Media-over-QUIC, SRT, WebRTC, RTSP, RTMP, HLS, using FFmpeg, GStreamer, VLC, OBS Studio, Python , Golang, Unity, Web browsers and more.
- Streams are automatically converted from a protocol to another
- Serve several streams at once in separate paths
- Reload the configuration without disconnecting existing clients (hot reloading)
- [Record streams](https://mediamtx.org/docs/features/record) to disk in fMP4 or MPEG-TS format
- [Playback recorded streams](https://mediamtx.org/docs/features/playback) from disk
- [Authenticate](https://mediamtx.org/docs/features/authentication) users with internal, HTTP or JWT authentication
- [Forward streams](https://mediamtx.org/docs/features/forward) to other servers
- [Proxy requests](https://mediamtx.org/docs/features/proxy) to other servers
- [Use the Web UI](https://mediamtx.org/docs/features/ui) to access streams, recordings, custom views and settings
- [Serve always-available streams](https://mediamtx.org/docs/features/always-available) even when the publisher is offline
- [Control](https://mediamtx.org/docs/features/control-api) the server through the Control API
- [Extract metrics](https://mediamtx.org/docs/features/metrics) from the server in a Prometheus-compatible format
- [Monitor performance](https://mediamtx.org/docs/features/monitor-performance) to investigate CPU and RAM consumption
- [Run hooks](https://mediamtx.org/docs/features/hooks) (external commands) when clients connect, disconnect, read or publish streams
- Compatible with Linux, Windows and macOS, does not require any dependency or interpreter, it's a single executable
- ...and many [others](https://mediamtx.org/docs/kickoff/introduction).
