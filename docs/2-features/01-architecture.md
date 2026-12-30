# Architecture

![architecture](architecture.svg)

The main purpose of _MediaMTX_ is to serve real-time media streams. Each stream is mapped to a unique _Path_, for instance there can be a stream on path `/stream1` and a different one on `/stream2`.

Streams can be [published and read](02-publish-and-read.md) by using a client that connects to _MediaMTX_ and communicates through a protocol, or even by using _MediaMTX_ as the client that connects to an existing server and pulls the stream (_Static sources_).

Streams ingested into _MediaMTX_ can be passed to a recorder to [record their content to disk](07-record.md).

Recordings produced by the recorded can be served back to users through the [playback server](08-playback.md).

Streams ingested into _MediaMTX_ can be forwarded to other servers by using [forward destinations](09-forward.md).

Finally, _MediaMTX_ provides some utilities that are meant to be used by administrators to monitor and control the software:

- The [Web UI](19-ui.md), that provides a ready-to-use interface to access streams, recordings, custom views and settings.
- The [Control API](20-control-api.md), that offers an API to query and change the configuration and the state of the server.
- The [Metrics server](21-metrics.md), that serves metrics in a standard format.
- The [Pprof server](22-monitor-performance.md) that allows to extract CPU and memory usage.
