# Media-over-QUIC

|           | supported codecs                                        |
| --------- | ------------------------------------------------------- |
| **video** | AV1, VP9, VP8, H265, H264                               |
| **audio** | Opus, FLAC, MPEG-4 Audio (AAC), G711 (PCMA, PCMU), LPCM |

Add the target URL inside `dest` of a `forward` entry:

```yml
paths:
  mypath:
    forward:
      - dest: moqt://user:pass@host:port/path
        # Transport protocol used to forward the stream. available values are "quic", "webtransport".
        moqTransport: quic
```

If username or password contain special characters (like ?, :, etc), they need to be [url-encoded](https://www.urlencoder.org/). Also avoid using colons (:) in usernames since they might be unsupported.

## Self-signed certificates

If the destination's TLS certificate is self-signed or invalid, you can provide the fingerprint of the certificate in order to validate it anyway. It can be obtained by running:

```sh
openssl s_client -quic -alpn moqt-23 -connect dest_host:dest_port </dev/null 2>/dev/null \
  | openssl x509 -noout -fingerprint -sha256 | cut -d '=' -f 2 | tr -d ':'
```

For WebTransport, replace `moqt-23` with `h3` and use the UDP HTTP/3 port (on _MediaMTX_ it's the one in `moqHTTP3Address`, default `8892`).

Add it to `destFingerprint`:

```yml
paths:
  mypath:
    forward:
      - dest: moqt://user:pass@host:port/path
        destFingerprint: FINGERPRINT
```
