# Media-over-QUIC clients

|           | supported codecs          |
| --------- | ------------------------- |
| **video** | AV1, VP9, VP8, H265, H264 |
| **audio** | Opus, MPEG-4 Audio (AAC)  |

Media-over-QUIC is a streaming protocol built upon cutting edge protocols (QUIC, HTTP3) and browser APIs (WebTransport, WebCodecs) that can be used to publish and read live media streams. It's slightly faster than WebRTC, has an advanced data recovery mechanism, supports additional codecs (FLAC and future ones), supports B-frames and is less complicated to route.

Media-over-QUIC has a wide range of features and variants, most of them in active development. This is what is currently supported:

- The server supports drafts 17 through 23 of the [MoQ Transport specification](https://datatracker.ietf.org/doc/html/draft-ietf-moq-transport) and prefers the newest version offered by the client.
- The server accepts both browsers (through HTTP/3 + WebTransport) and native QUIC clients.
- The server support the `PUBLISH` and `SUBSCRIBE` messages only, which are the ones meant to be used with a routing solution like _MediaMTX_.
- The server uses the MOQT Streaming Format (MSF) to advertise tracks, described in [this specification](https://datatracker.ietf.org/doc/html/draft-ietf-moq-msf), in particular version `-02`. It supports a single full catalog per session only.
- The server uses the Low Overhead Media Container (LOC) to ship media, described in [this specification](https://datatracker.ietf.org/doc/html/draft-ietf-moq-loc), in particular version `-05`. Track timescale is set at track-level and every media object must have a timestamp.
- Web pages are hosted through a HTTP/2 listener, while the WebTransport endpoint is hosted through a HTTP/3 listener. This hybrid setup allows to use self-signed certificates, that are normally forbidden when using exclusively HTTP/3.

There are some server requirements:

- HTTPS is mandatory.
- Clients must be able to access both the HTTP/2 listener (`:8892/TCP`) and the HTTP/3 listener (`:8892/UDP`).
- If the server is behind Docker, NAT or a firewall, expose and forward both `8892/TCP` and `8892/UDP` to the server.

And there are some client (browser) requirements:

- If the server certificate is self-signed, the browser must support the [serverCertificatesHashes option](https://caniuse.com/mdn-api_webtransport_webtransport_options_servercertificatehashes_parameter) (all modern browsers do).
- The browser must support [WebTransport](https://caniuse.com/webtransport) and [WebCodecs](https://caniuse.com/webcodecs) (all modern browsers do).
- When publishing tracks, the browser must support [MediaStreamTrackProcessor](https://caniuse.com/mdn-api_mediastreamtrackprocessor) (only Chrome does).

You can publish a stream with Media-over-QUIC and a web browser by visiting:

```
https://localhost:8892/mystream/publish
```

You can also publish with native QUIC clients by connecting directly to `moqQUICAddress` (default is `:8893`).
