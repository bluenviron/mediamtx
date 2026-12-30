# GStreamer

GStreamer can read a stream from the server by using the [RTSP](04-rtsp.md), [RTMP](05-rtmp.md), [HLS](06-hls.md), [SRT](02-srt.md) and [WebRTC](03-webrtc.md) protocols. The recommended one is RTSP.

## GStreamer and RTSP

```sh
gst-launch-1.0 rtspsrc location=rtsp://127.0.0.1:8554/mystream latency=0 ! decodebin ! autovideosink
```

If [RTSP Encryption](../2-features/25-rtsp-specific-features.md#encryption) is enabled:

```sh
gst-launch-1.0 rtspsrc tls-validation-flags=0 do-rtcp=0 location=rtsps://127.0.0.1:8322/mystream latency=0 ! decodebin ! autovideosink
```

If you want to change the [RTSP transport protocol](../2-features/25-rtsp-specific-features.md#transport-protocols), you can use the `protocols` property:

```sh
gst-launch-1.0 rtspsrc protocols=tcp location=rtsp://127.0.0.1:8554/mystream latency=0 ! decodebin ! autovideosink
```

Available options are:

- `protocols=tcp` to pick the TCP transport protocol
- `protocols=udp` to pick the UDP transport protocol
- `protocols=udp-mcast` to pick the UDP-multicast transport protocol

## GStreamer and RTMP

GStreamer supports reading streams with the RTMP protocol, but the path must be composed by at least two elements, for instance `my/streamm`:

```sh
gst-launch-1.0 rtmpsrc location=rtmp://localhost:1935/my/streamm ! flvdemux name=d \
d.video ! queue ! decodebin ! autovideosink
```

if [RTMP Encryption](../2-features/26-rtmp-specific-features.md) is enabled:

```sh
gst-launch-1.0 rtmp2src location=rtmps://localhost:1936/my/streamm tls-validation-flags=0 \
! flvdemux name=d \
d.video ! queue ! decodebin ! videoconvert ! autovideosink \
d.audio ! queue max-size-time=6000000000 \
! decodebin ! audioconvert ! audioresample ! autoaudiosink
```

## GStreamer and SRT

```sh
gst-launch-1.0 srtsrc uri="srt://localhost:8890?streamid=read:mystream" ! tsdemux ! decodebin ! autovideosink
```

## GStreamer and WebRTC

GStreamer supports reading streams with WebRTC/WHEP, although track codecs must be specified in advance through the `video-caps` and `audio-caps` parameters. Furthermore, if audio is not present, `audio-caps` must be set anyway and must point to a PCMU codec. For instance, the command for reading a video-only H264 stream is:

```sh
gst-launch-1.0 whepsrc whep-endpoint=http://127.0.0.1:8889/stream/whep use-link-headers=true \
video-caps="application/x-rtp,media=video,encoding-name=H264,payload=127,clock-rate=90000" \
audio-caps="application/x-rtp,media=audio,encoding-name=PCMU,payload=0,clock-rate=8000" \
! rtph264depay ! decodebin ! autovideosink
```

While the command for reading an audio-only Opus stream is:

```sh
gst-launch-1.0 whepsrc whep-endpoint="http://127.0.0.1:8889/stream/whep" use-link-headers=true \
audio-caps="application/x-rtp,media=audio,encoding-name=OPUS,payload=111,clock-rate=48000,encoding-params=(string)2" \
! rtpopusdepay ! decodebin ! autoaudiosink
```

While the command for reading a H264 and Opus stream is:

```sh
gst-launch-1.0 whepsrc whep-endpoint=http://127.0.0.1:8889/stream/whep use-link-headers=true \
video-caps="application/x-rtp,media=video,encoding-name=H264,payload=127,clock-rate=90000" \
audio-caps="application/x-rtp,media=audio,encoding-name=OPUS,payload=111,clock-rate=48000,encoding-params=(string)2" \
! decodebin ! autovideosink
```
