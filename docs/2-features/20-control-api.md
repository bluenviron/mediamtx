# Control API

MediaMTX Fusion follows the upstream MediaMTX Control API version. Use the same `/v3` prefix for upstream endpoints, GB28181 receivers and live statistics. The standalone SIP demo and the Prometheus metrics endpoint have their own routes.

The server can be queried and controlled with an API, that can be enabled by toggling the `api` parameter in the configuration:

```yml
api: yes
```

To obtain a list of active paths, run:

```
curl http://127.0.0.1:9997/v3/paths/list
```

The control API is documented in the [Control API Reference page](../6-references/2-control-api.md) and in the [OpenAPI / Swagger file](https://github.com/bluenviron/mediamtx/blob/{version_tag}/api/openapi.yaml).

Be aware that by default the Control API is accessible by localhost only; to increase visibility or enforce authentication, check [Authentication](04-authentication.md).

## GB28181 receivers

A signaling controller can call `POST /v3/gb28181/open` and receive a bound port, SSRC and session ID in one response. Use `GET /v3/gb28181/list`, `GET /v3/gb28181/get/{stream}` and `POST /v3/gb28181/close` to manage temporary sessions. See [temporary receivers](../3-publish/23-gb28181.md#temporary-receivers-through-the-control-api) for examples.

## Live statistics

`GET /v3/stats` returns active media `connections`, HTTP playback `outputs` and configuration `operations`. Connection states are `publish`, `read` and `forward`. Each connection reports its type, path, creation time, traffic and available peer, codec and framing details. HTTP-FLV and HTTP-fMP4 report the selected tracks. Other protocols list path codecs. The response excludes URL queries and credentials.

```sh
curl http://127.0.0.1:9997/v3/stats
```

To disconnect a session with `kickable: true`, send `POST /v3/stats/kick/{type}/{id}` using its current type and UUID. This requires Control API access. GB28181 inputs use their path as the logical ID and remain under the control of the signaling service. Stop them through that service to release the corresponding route.

`GET /v3/paths/get/{path}` exposes `inboundVideoFrames` and GB28181 details in `source.gb28181`. The same GB28181 fields appear under `typeSpecific` in `GET /v3/paths/static-sources/get/{path}`. See [protocol statistics](21-metrics.md#protocol-statistics) for units and counter lifetimes.
