# FFmpeg

FFmpeg can read a stream from the server the [RTSP](04-rtsp.md), [RTMP](05-rtmp.md), [HLS](06-hls.md) and [SRT](02-srt.md) protocols. The recommended one is RTSP.

## FFmpeg and RTSP

```sh
ffmpeg -i rtsp://localhost:8554/mystream -c copy output.mp4
```

If [RTSP Encryption](../2-features/25-rtsp-specific-features.md#encryption) is enabled:

```sh
ffmpeg -i rtsps://localhost:8322/mystream -c copy output.mp4
```

If you want to change the [RTSP transport protocol](../2-features/25-rtsp-specific-features.md#transport-protocols), you can do that by using the `-rtsp_transport` flag:

```sh
ffmpeg -rtsp_transport tcp -i rtsp://localhost:8554/mystream -c copy output.mp4
```

Available options are:

- `-rtsp_transport tcp` to pick the TCP transport protocol
- `-rtsp_transport udp` to pick the UDP transport protocol
- `-rtsp_transport udp_multicast` to pick the UDP-multicast transport protocol

## FFmpeg and RTMP

```sh
ffmpeg -i rtmp://localhost:1935/mystream -c copy output.mp4
```

if [RTMP Encryption](../2-features/26-rtmp-specific-features.md) is enabled:

```sh
ffmpeg -i rtmps://localhost:1936/mystream -c copy output.mp4
```

In order to read tracks that make use of modern codecs (AV1, VP9, H265, Opus, FLAC, AC-3) and in order to read multiple video or audio tracks, the `-rtmp_enhanced_codecs` flag must be present and filled with the following values:

```sh
ffmpeg -rtmp_enhanced_codecs ac-3,av01,avc1,ec-3,fLaC,hvc1,.mp3,mp4a,Opus,vp09 \
-i rtmp://localhost/mystream -c copy output.mp4
```

## FFmpeg and SRT

```sh
ffmpeg -i 'srt://localhost:8890?streamid=read:test' -c copy output.mp4
```
