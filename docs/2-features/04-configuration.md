# Configuration

_MediaMTX_ can be configured through parameters that are listed and commented in the [configuration file](../6-references/1-configuration-file.md) (`mediamtx.yml`).

## Change the configuration

There are several ways to change configuration parameters:

1. Edit the configuration file.

   When installing the server as a [standalone binary](../1-kickoff/2-install.md#standalone-binary), the configuration file is included into the release bundle.

   When installing the server as a [Docker container](../1-kickoff/2-install.md#docker-container), you need to download the configuration file in a local folder, mount the folder and point `MediaMTX` to the file in the folder:

   ```sh
   mkdir mediamtx-config
   wget https://raw.githubusercontent.com/bluenviron/mediamtx/{version_tag}/mediamtx.yml -O mediamtx-config/mediamtx.yml
   docker run --rm -it \
   -p 8554:8554 \
   -p 1935:1935 \
   -p 8888:8888 \
   -p 8889:8889 \
   -p 8892:8892 \
   -p 8890:8890/udp \
   -p 8189:8189/udp \
   -p 8892:8892/udp \
   -p 8893:8893/udp \
   -v "$PWD/mediamtx-config:/etc/mediamtx" \
   -w /etc/mediamtx \
   bluenviron/mediamtx:1 ./mediamtx.yml
   ```

   You can edit the configuration file when the server is running (hot reloading). Changes are detected and applied without disconnecting existing clients, whenever it's possible.

2. Use environment variables, in the format `MTX_PARAMNAME`, where `PARAMNAME` is the uppercase name of a parameter. For instance, the `rtspAddress` parameter can be overridden in the following way:

   ```sh
   MTX_RTSPADDRESS="127.0.0.1:8554" ./mediamtx
   ```

   Parameters that have array as value can be overridden by setting a comma-separated list. For example:

   ```sh
   MTX_RTSPTRANSPORTS="tcp,udp"
   ```

   Parameters in maps can be overridden by using underscores, in the following way:

   ```sh
   MTX_PATHS_TEST_SOURCE=rtsp://myurl ./mediamtx
   ```

   Parameters in lists can be overridden in the same way as parameters in maps, using their position like an additional key. This is particularly useful if you want to use internal users but define credentials through environment variables:

   ```sh
   MTX_AUTHINTERNALUSERS_0_USER=username
   MTX_AUTHINTERNALUSERS_0_PASS=password
   ```

   This method is particularly useful when using Docker; any configuration parameter can be changed by passing environment variables with the `-e` flag:

   ```sh
   docker run --rm -it \
   --network=host \
   -e MTX_PATHS_TEST_SOURCE=rtsp://myurl \
   bluenviron/mediamtx:1
   ```

3. Use the [Control API](20-control-api.md).

## Validate the configuration

You can validate a configuration file without starting the server:

```sh
./mediamtx --validate-conf=/path/to/mediamtx.yml
```

## Encrypt the configuration

The configuration file can be entirely encrypted for security purposes by using the `crypto_secretbox` function of the NaCL library. An online tool for performing this operation is [available here](https://play.golang.org/p/rX29jwObNe4).

After performing the encryption, put the base64-encoded result into the configuration file, and launch the server with the `MTX_CONFKEY` variable:

```sh
MTX_CONFKEY=mykey ./mediamtx
```

## Web UI

To use the dashboard, [build MediaMTX with the embedded Web UI assets](../7-misc/1-compile.md#embed-the-web-ui). Then set the following in `mediamtx.yml`:

```yml
ui: true
api: true
pprof: true
playback: true
```

MediaMTX rejects `ui: true` unless the [Control API](20-control-api.md), [PPROF](22-monitor-performance.md), and [playback server](09-playback.md) are all enabled. Keep access to administrative services restricted to trusted users or networks; see [Authentication](05-authentication.md).

Open `https://localhost:8050/` when running MediaMTX locally. The UI is HTTPS only, and `uiAddress` defaults to `:8050`. With the default `uiServerCert: auto.crt` and `uiServerKey: auto.key`, MediaMTX reuses the files if present or generates a self-signed pair in its working directory, as it does for MoQ. A browser may warn about or reject a self-signed certificate. For normal deployments, set both options to a certificate trusted by your browsers and its matching private key.

The UI serves these endpoints on the same origin only when the corresponding service is enabled:

| Endpoint | Configuration option |
| --- | --- |
| `/api` | `api` |
| `/hls` | `hls` |
| `/webrtc` | `webrtc` |
| `/moq` | `moq` |
| `/playback` | `playback` |
| `/pprof` | `pprof` |
| `/metrics` | `metrics` |

Enable the server for the dashboard's selected live protocol to play live streams. MoQ WebTransport at `/moq` uses HTTP/3 over UDP on the same port as the TCP HTTPS listener. To use it, allow UDP as well as TCP on the configured port (`8050` by default).
