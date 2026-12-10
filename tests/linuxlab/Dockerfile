# Tools image for the PATRIK VPN Linux lab (tests/linuxlab). Small on purpose:
# Alpine plus the system tools the platform layer drives (iproute2, nftables)
# and the tools the verification uses (tcpdump, dig, curl, wg, openvpn). The PATRIK
# binaries are host-built (CGO disabled) and bind-mounted at /opt/patrik.
FROM alpine:3.21
RUN apk add --no-cache iproute2 nftables tcpdump curl bind-tools iputils wireguard-tools-wg ca-certificates procps openvpn
