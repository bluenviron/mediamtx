# Start on boot

## Docker container

Drop `--rm -it`, add a `--name` and `--restart=always`:

```sh
docker run \
--name=mediamtx \
--restart=always \
-p 8554:8554 \
-p 1935:1935 \
-p 8888:8888 \
-p 8889:8889 \
-p 8892:8892 \
-p 8050:8050 \
-p 8890:8890/udp \
-p 8189:8189/udp \
-p 8892:8892/udp \
-p 8893:8893/udp \
-p 8050:8050/udp \
-v ./mediamtx-conf:/etc/mediamtx \
-w /etc/mediamtx \
bluenviron/mediamtx:1
```

## Ubuntu/Debian package

If you installed _MediaMTX_ with the Ubuntu/Debian package, then the server is already started on boot. You can disable start on boot by using:

```sh
sudo systemctl disable mediamtx
```

or re-enable it:

```sh
sudo systemctl enable mediamtx
```

## Standalone binary, Linux

On most Linux distributions (including Ubuntu and Debian, but not OpenWrt), _systemd_ is in charge of managing services and starting them on boot.

Move the server executable and configuration in global folders:

```sh
sudo mkdir -p /usr/local/bin /usr/local/etc/mediamtx
sudo mv mediamtx /usr/local/bin/
sudo mv mediamtx.yml /usr/local/etc/mediamtx/
```

Create a _systemd_ service:

```sh
sudo tee /etc/systemd/system/mediamtx.service >/dev/null << EOF
[Unit]
After=network.target

[Service]
ExecStart=/usr/local/bin/mediamtx /usr/local/etc/mediamtx/mediamtx.yml
DynamicUser=yes
StateDirectory=mediamtx
WorkingDirectory=/var/lib/mediamtx

[Install]
WantedBy=multi-user.target
EOF
```

If SELinux is enabled (for instance in case of RedHat, Rocky, CentOS++), add correct security context:

```sh
semanage fcontext -a -t bin_t /usr/local/bin/mediamtx
restorecon -Fv /usr/local/bin/mediamtx
```

Enable and start the service:

```sh
sudo systemctl daemon-reload
sudo systemctl enable mediamtx
sudo systemctl start mediamtx
```

## Standalone Binary, OpenWrt

Move the server executable and configuration in global folders:

```sh
mkdir -p /usr/local/bin
mv mediamtx /usr/local/bin/
mkdir -p /usr/local/etc/mediamtx
mv mediamtx.yml /usr/local/etc/mediamtx/
```

Create a procd service:

```sh
tee /etc/init.d/mediamtx >/dev/null << EOF
#!/bin/sh /etc/rc.common
USE_PROCD=1
START=95
STOP=01
start_service() {
    procd_open_instance
    procd_set_param command /bin/sh -c 'cd /usr/local/etc/mediamtx && exec /usr/local/bin/mediamtx'
    procd_set_param stdout 1
    procd_set_param stderr 1
    procd_close_instance
}
EOF
```

Enable and start the service:

```sh
chmod +x /etc/init.d/mediamtx
/etc/init.d/mediamtx enable
/etc/init.d/mediamtx start
```

Read the server logs:

```sh
logread
```

## Standalone Binary, Windows

Download the [WinSW v2 executable](https://github.com/winsw/winsw/releases) and place it into the same folder of `mediamtx.exe`.

In the same folder, create a file named `WinSW-x64.xml` with this content:

```xml
<service>
  <id>mediamtx</id>
  <name>mediamtx</name>
  <description></description>
  <executable>%BASE%/mediamtx.exe</executable>
</service>
```

Open a terminal, navigate to the folder and run:

```
WinSW-x64 install
```

The server is now installed as a system service and will start at boot time.
