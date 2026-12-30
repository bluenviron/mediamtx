# VLC

VLC can read a stream from the server by using the [RTSP](04-rtsp.md), [RTMP](05-rtmp.md), [HLS](06-hls.md) and [SRT](02-srt.md) protocols. The recommended one is RTSP.

In order to minimize latency, it is also suggested to change the `Network caching` parameter of VLC:

1. Open VLC, _Tools_, _Preferences_, _Show Settings_, _All_, page _Input / Codecs_.
2. Find the _Network caching (ms)_ parameter, set it to `50`. Save

## VLC and RTSP

Open the following URL:

```
rtsp://localhost:8554/mystream
```

If you are using Ubuntu, be aware that the VLC version shipped with Ubuntu &ge; 21.10 doesn't support playing RTSP due to a license issue (read [here](https://bugs.debian.org/cgi-bin/bugreport.cgi?bug=982299) and [here](https://stackoverflow.com/questions/69766748/cvlc-cannot-play-rtsp-omxplayer-instead-can)). To fix the issue, remove the default VLC instance and install the snap version:

```sh
sudo apt purge -y vlc
sudo snap install vlc
```

If [RTSP Encryption](../2-features/25-rtsp-specific-features.md#encryption) is enabled, at the moment VLC doesn't support reading encrypted RTSP streams. You can use a local proxy like [stunnel](https://www.stunnel.org), [nginx](https://nginx.org/) or a _MediaMTX_ instance to decrypt streams before reading them.

If you want to change the [RTSP transport protocol](../2-features/25-rtsp-specific-features.md#transport-protocols), you can do that in this way:

- if you want to use the TCP transport protocol, add the `--rtsp-tcp` flag:

  ```sh
  vlc --network-caching=50 --rtsp-tcp rtsp://localhost:8554/mystream
  ```

- If you want to use the UDP-multicast transport protocol, append `?vlcmulticast` to the URL:

  ```sh
  vlc --network-caching=50 rtsp://localhost:8554/mystream?vlcmulticast
  ```

## VLC and RTMP

Open the following URL:

```
rtmp://localhost/mystream
```

## VLC and SRT

Open the following URL:

```
srt://localhost:8890?streamid=read:mystream
```
