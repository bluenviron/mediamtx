# RTSP

|           | supported codecs                                                                          |
| --------- | ----------------------------------------------------------------------------------------- |
| **video** | AV1, VP9, VP8, H265, H264, MPEG-4 Video (H263, Xvid), MPEG-1/2 Video, M-JPEG              |
| **audio** | Opus, MPEG-4 Audio (AAC), MPEG-1/2 Audio (MP3), AC-3, G726, G722, G711 (PCMA, PCMU), LPCM |
| **other** | KLV, MPEG-TS, any RTP-compatible codec                                                    |

Add the target URL inside `dest` of a `forward` entry:

```yml
paths:
  mypath:
    forward:
      # Use rtsp:// for plain RTSP and rtsps:// for encrypted RTSP.
      - dest: rtsp://user:pass@host:port/path
```

If username or password contain special characters (like ?, :, etc), they need to be [url-encoded](https://www.urlencoder.org/). Also avoid using colons (:) in usernames since they might be unsupported.

## Self-signed certificates

If the destination uses RTSPS and its TLS certificate is self-signed or invalid, you can provide the fingerprint of the certificate in order to validate it anyway. It can be obtained by running:

```sh
openssl s_client -connect dest_host:dest_port </dev/null 2>/dev/null \
  | openssl x509 -noout -fingerprint -sha256 | cut -d '=' -f 2 | tr -d ':'
```

Add it to `destFingerprint`:

```yml
paths:
  mypath:
    forward:
      - dest: rtsps://user:pass@host:port/path
        destFingerprint: FINGERPRINT
```

The stream can also be forwarded through a WebSocket, which is useful to pass through HTTP proxies and gateways:

```yml
paths:
  mypath:
    forward:
      # Use rtsp+ws:// for a plain WebSocket and rtsps+ws:// for a secure WebSocket.
      - dest: rtsps+ws://user:pass@host:port/path
```
