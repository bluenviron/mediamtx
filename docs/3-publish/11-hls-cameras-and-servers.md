# HLS cameras and servers

|           | supported codecs               |
| --------- | ------------------------------ |
| **video** | AV1, VP9, H265, H264           |
| **audio** | Opus, FLAC, MPEG-4 Audio (AAC) |
| **other** | KLV (MPEG-TS-based HLS only)   |

HLS is a streaming protocol that works by splitting streams into segments, and by serving these segments and a playlist with the HTTP protocol. You can use _MediaMTX_ to connect to one or several existing HLS servers and read their media streams:

```yml
paths:
  proxied:
    # Use hls:// for plain HTTP and hlss:// for HTTPS.
    source: hls://user:pass@host:port/path
```

If username or password contain special characters (like ?, :, etc), they need to be [url-encoded](https://www.urlencoder.org/). Also avoid using colons (:) in usernames since they might be unsupported.

If host is a stateless IPv6 address, wrap the address in square brackets and write the zone separator `%` as `%25`, for example `hls://[fe80::1234:5678:9abc:def0%25eth0]:8080/path`.

The resulting stream will be available on path `/proxied`.

## Self-signed certificates

If the source uses HTTPS and its TLS certificate is self-signed or invalid, you can provide the fingerprint of the certificate in order to validate it anyway. It can be obtained by running:

```sh
openssl s_client -connect source_host:source_port </dev/null 2>/dev/null \
  | openssl x509 -noout -fingerprint -sha256 | cut -d '=' -f 2 | tr -d ':'
```

Add it to `sourceFingerprint`:

```yml
paths:
  proxied:
    source: hlss://user:pass@host:port/path
    sourceFingerprint: FINGERPRINT
```
