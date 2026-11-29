# WebRTC

|           | supported codecs              |
| --------- | ----------------------------- |
| **video** | AV1, VP9, VP8, H265, H264     |
| **audio** | Opus, G722, G711 (PCMA, PCMU) |
| **other** | KLV                           |

We support forwarding streams by using the WebRTC protocol and the WHIP extension. Add the target URL inside `dest` of a `forward` entry:

```yml
paths:
  mypath:
    forward:
      # use whip:// for plain HTTP and whips:// for HTTPS.
      - dest: whip://host:port/mystream/whip
```

If the remote server is a _MediaMTX_ instance, remember to add a `/whip` suffix after the stream name, since in _MediaMTX_ [it's part of the WHIP URL](../3-publish/05-webrtc-clients.md).

## Authentication

If you need to use HTTP Basic authentication (user / password), put the credentials in the URL:

```yml
paths:
  mypath:
    forward:
      - dest: whip://user:pass@host:port/path
```

If username or password contain special characters (like ?, :, etc), they need to be [url-encoded](https://www.urlencoder.org/). Also avoid using colons (:) in usernames since they might be unsupported.

Otherwise if you need to use a token / header header to authenticate, fill `whipBearerToken`:

```yml
paths:
  mypath:
    forward:
      - dest: whip://host:port/path
        # Token to insert in the Authorization: Bearer header.
        whipBearerToken: ""
```

## Self-signed certificates

If the destination uses HTTPS and its TLS certificate is self-signed or invalid, you can provide the fingerprint of the certificate in order to validate it anyway. It can be obtained by running:

```sh
openssl s_client -connect dest_host:dest_port </dev/null 2>/dev/null \
  | openssl x509 -noout -fingerprint -sha256 | cut -d '=' -f 2 | tr -d ':'
```

Add it to `destFingerprint`:

```yml
paths:
  mypath:
    forward:
      - dest: whips://host:port/mystream/whip
        destFingerprint: FINGERPRINT
```
