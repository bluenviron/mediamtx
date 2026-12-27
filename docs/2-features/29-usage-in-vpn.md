# Usage in VPN

In a VPN, the maximum size of a UDP packet (MTU) is usually lower than the one in a bare metal network, since a part of the packet is used by the VPN itself. This prevents _MediaMTX_ from writing UDP packets correctly. You can fix the issue by decreasing the maximum size of produced UDP packets:

```yml
# tune according to the maximum MTU available in the VPN.
udpMaxPayloadSize: 1300
```
