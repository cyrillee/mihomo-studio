# Third-Party Notices & Container Image Licensing

> **Important:** While the **Mihomo Studio** application source code in this repository is licensed under the **MIT License** (see root [`LICENSE`](../LICENSE)), the built single-container Docker image (`deploy/nas.Dockerfile`) bundles unmodified third-party binaries and geodata assets that are distributed under **GPL-3.0** and **MaxMind GeoLite2 (CC BY-SA 4.0)** terms. Therefore, **the combined container image as a whole is NOT exclusively MIT-licensed** (`MIT AND GPL-3.0-only AND CC-BY-SA-4.0`).

All bundled license texts are included inside the container under `/usr/local/share/licenses/`.

---

## 1. Mihomo Studio (Application & NAS Local Server)

- **License:** MIT License
- **Copyright:** Copyright (c) 2026 K (original Mihomo Studio authors and contributors)
- **License file:** `/usr/local/share/licenses/mihomo-studio-MIT.txt` (repository root `LICENSE`)

---

## 2. MetaCubeX / mihomo (`v1.19.35`)

- **Component:** Unmodified standalone `mihomo` binary (`/usr/local/bin/mihomo`), executed strictly as an isolated subprocess (`mihomo -v`, `mihomo -t`) for offline configuration validation — not statically or dynamically linked into `nas-server`.
- **Release Asset:** `mihomo-linux-amd64-compatible-v1.19.35.gz`
- **Pinned SHA-256:** `798912cbd19709af3851cfa774870c60750f6475d78dbf3379b56c68cd81ed6f`
- **Corresponding Source Code:** <https://github.com/MetaCubeX/mihomo/tree/v1.19.35>
- **License:** GNU General Public License v3.0 (`GPL-3.0-only`)
- **License file:** `/usr/local/share/licenses/mihomo-GPL-3.0.txt`

---

## 3. MetaCubeX / meta-rules-dat (Geodata Assets)

- **Components:** `country.mmdb`, `geoip.dat`, `geosite.dat`, and `GeoLite2-ASN.mmdb` (installed at `/usr/local/share/mihomo/ASN.mmdb` per upstream `mihomo` default path convention).
- **Source & Release:** <https://github.com/MetaCubeX/meta-rules-dat>
- **License:** GNU General Public License v3.0 (`GPL-3.0-only`)
- **License file:** `/usr/local/share/licenses/meta-rules-dat-GPL-3.0.txt`

---

## 4. MaxMind GeoLite2 Attribution

The bundled `GeoLite2-ASN.mmdb` (installed as `ASN.mmdb`) and `country.mmdb` datasets distributed via `MetaCubeX/meta-rules-dat` incorporate GeoLite2 data created by MaxMind, available from <https://www.maxmind.com> (Creative Commons Attribution-ShareAlike 4.0 International License / `CC-BY-SA-4.0`).
