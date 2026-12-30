# Basic usage

[Publish](../2-features/02-publish-and-read.md) a stream. For instance, you can publish a stream from a MP4 file with [FFmpeg and the RTSP protocol](../3-publish/17-ffmpeg.md#ffmpeg-as-a-rtsp-client):

```sh
ffmpeg -re -stream_loop -1 -i file.mp4 -c copy \
-f rtsp rtsp://localhost:8554/mystream
```

[Read](../2-features/02-publish-and-read.md) the stream. For instance, you can read the stream with a [Web browser and WebRTC](../4-read/07-web-browsers.md#webrtc) by visiting:

```
http://localhost:8889/mystream
```
