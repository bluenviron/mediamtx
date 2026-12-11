# WebRTC servers

|           | supported codecs              |
| --------- | ----------------------------- |
| **video** | AV1, VP9, VP8, H265, H264     |
| **audio** | Opus, G722, G711 (PCMA, PCMU) |

In order to ingest a WebRTC stream from a remote server, add the corresponding WHEP URL into the `source` parameter of a path:

```yml
paths:
  proxied:
    # Use whep:// for plain HTTP and wheps:// for HTTPS.
    source: whep://host:port/path
```

If host is a stateless IPv6 address, wrap the address in square brackets and write the zone separator `%` as `%25`, for example `whep://[fe80::1234:5678:9abc:def0%25eth0]:8889/path`.

If the remote server is a _MediaMTX_ instance, remember to add a `/whep` suffix after the stream name, since in _MediaMTX_ [it's part of the WHEP URL](../4-read/03-webrtc.md):

```yml
paths:
  proxied:
    source: whep://host:port/mystream/whep
```

## Authentication

If you need to use HTTP Basic authentication (user / password), put the credentials in the URL:

```yml
paths:
  proxied:
    source: whep://user:pass@host:port/path
```

If username or password contain special characters (like ?, :, etc), they need to be [url-encoded](https://www.urlencoder.org/). Also avoid using colons (:) in usernames since they might be unsupported.

Otherwise if you need to use a token / header header to authenticate, fill `whepBearerToken`:

```yml
paths:
  proxied:
    source: whep://host:port/path
    # Token to insert in the Authorization: Bearer header.
    whepBearerToken: ""
```

## Self-signed certificates

If the source's TLS certificate is self-signed or invalid, you can provide the fingerprint of the certificate in order to validate it anyway. It can be obtained by running:

```sh
openssl s_client -connect source_host:source_port </dev/null 2>/dev/null \
  | openssl x509 -noout -fingerprint -sha256 | cut -d '=' -f 2 | tr -d ':'
```

Add it to `sourceFingerprint`:

```yml
paths:
  proxied:
    source: wheps://host:port/path
    sourceFingerprint: FINGERPRINT
```
