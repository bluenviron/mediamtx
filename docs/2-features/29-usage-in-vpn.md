# Usage in VPN

In a VPN, the maximum size of a UDP packet (MTU) is usually lower than in a bare metal network, since a part of the packet is used by the VPN itself. Decrease the maximum size of outbound UDP packets:

```yml
# tune according to the maximum MTU available in the VPN.
udpMaxPayloadSize: 1300
```
