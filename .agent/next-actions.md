# Next actions — session 5 handoff (updated after the Vercel request)

1. **User:** get any Linux server with a public IPv4 + open UDP port (VPS or free cloud tier; Vercel cannot run a VPN — see docs/SERVER-SETUP.md), run `sudo bash patrik-wg.sh install && sudo bash patrik-wg.sh add laptop`, import `laptop.conf` in the installed desktop app, connect. First real-world evidence for the whole chain.
2. **User (optional):** for the website on Vercel, create a Vercel access token that may create projects/deployments (the `vck_` key returned 403) and revoke the key pasted in chat. Then: create project `patrik-vpn` (root `apps/web`, Next.js) and deploy; `.vercelignore` is ready.
3. Engineering: docs/prompts/phase-2-professional.fa.md (Android .conf/QR import, desktop polish, signed 0.2.0).
4. Backend regression with patrik-test-pg/redis running (not run in session 5; backend unchanged).
