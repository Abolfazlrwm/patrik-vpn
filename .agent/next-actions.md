# Next actions — after publishing to GitHub (session 5)

Repository: https://github.com/Abolfazlrwm/patrik-vpn (public). CI green on Linux/Windows/Android/security (run 48566222269).

1. **User:** free path to a working VPN — Cloudflare WARP profile via wgcf (needs the user's OK; registers a WARP account), or a friend's machine abroad running `infrastructure/vpn-nodes/patrik-wg.sh`.
2. macOS desktop build: trigger "CI" manually (Actions → CI → Run workflow) when hosted macOS capacity is available; fix anything it reports.
3. Engineering: docs/prompts/phase-2-professional.fa.md (Android .conf/QR import, signed 0.2.0 release with GitHub Release artefacts, Windows elevated verification).
4. Website on Vercel needs a token with project/deployment permission (the supplied `vck_` key was read-only; it should be revoked).
