# Your own PATRIK VPN server in one command

## Why not Vercel (or Netlify, Cloudflare Pages …)

WireGuard needs a machine that **receives UDP packets on a fixed port and runs permanently** with
kernel networking (a TUN/WireGuard interface, IP forwarding, NAT). Serverless/website platforms only
run short HTTP request handlers: no UDP, no long-running process, no network interfaces. A VPN
server cannot run there. Vercel *can* host the public website (`apps/web`); see the end of this file.

## What works

Any Linux machine with a public IPv4 address and an open UDP port:

| Option | Notes |
| --- | --- |
| Small VPS (1 vCPU / 512 MB–1 GB is enough) | Hetzner, DigitalOcean, Vultr, Linode, OVH … typically a few USD/month |
| Free cloud tiers | Oracle Cloud "Always Free" VM, Google Cloud e2-micro free tier (check current terms; card verification is usually required) |
| A machine at home / office | Needs a public IP or router port forwarding for UDP (CGNAT connections cannot accept incoming UDP) |

Choose a location outside the network you want to bypass, and check that your provider's terms allow
running a VPN for yourself.

## Install (Ubuntu 22.04/24.04, Debian 12)

```bash
# on the server, as root or with sudo
curl -fsSLO <raw URL of infrastructure/vpn-nodes/patrik-wg.sh>   # or copy the file with scp
sudo bash patrik-wg.sh install
sudo bash patrik-wg.sh add laptop        # prints a QR code and writes /etc/wireguard/clients/laptop.conf
```

Open **UDP 51820** in the provider's firewall / security group. Copy `laptop.conf` to your PC
(`scp root@SERVER:/etc/wireguard/clients/laptop.conf .`) and import it in PATRIK VPN →
*Use my own WireGuard server* → *My servers*. Phones: scan the QR with the official WireGuard app.

Other commands: `list`, `show NAME`, `remove NAME` (the removed key stops working immediately).
Settings via environment: `WG_PORT`, `WG_SUBNET`, `WG_DNS`, `WG_ENDPOINT` (public IP or DNS name).

## Verified

`infrastructure/vpn-nodes/test-patrik-wg.ps1` runs the script in an `ubuntu:24.04` container on Docker
Desktop exactly as on a VPS (apt install, keys, NAT), connects a second container with the generated
file via `wg-quick`, and checks: handshake, in-tunnel ping, internet egress through the server's NAT,
that the PATRIK importer accepts the file, root-only file permissions, refusal of re-install and bad
names, and that a removed client can no longer pass traffic. This is a **container test**, not a
deployment on a real VPS; systemd service start (`wg-quick@wg0`) is not exercised in the container.

## Website on Vercel

`apps/web` deploys to Vercel with root directory `apps/web` (framework Next.js). Without
`API_ORIGIN` the build switches account pages off (they redirect to the download page) because no PATRIK
API is running. Needs a Vercel **access token with permission to create projects/deployments**
(Account Settings → Tokens), not an AI Gateway key.
