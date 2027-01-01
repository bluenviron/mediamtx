# Upgrade

If you have an existing _MediaMTX_ installation, you can upgrade it to the latest version. The procedure depends on how _MediaMTX_ was installed.

## Docker container

Stop and remove the container:

```sh
docker stop id-of-mediamtx-container
docker rm id-of-mediamtx-container
```

Remove the _MediaMTX_ image from cache:

```sh
docker rm bluenviron/mediamtx:1
```

Then recreate the container as described in [Install](2-install.md#docker-container).

## Ubuntu/Debian package

The DEB package automatically installs an APT repository. Update APT cache and then _MediaMTX_:

```sh
sudo apt update
sudo apt install --only-upgrade mediamtx1
```

## Standalone binary

The standalone binary comes with an upgrade utility that can be launched with:

```sh
./mediamtx --upgrade
```

This will replace the _MediaMTX_ executable with its latest version. Privileges to write to the executable location are required.

## Arch Linux package

Repeat the installation procedure.

## FreeBSD package

Repeat the installation procedure.
