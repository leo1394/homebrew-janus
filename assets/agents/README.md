Initial agent brand artwork came from Lobe Icons static PNG 2.12.0 (light variant). Official replacements are recorded below.
Source: https://github.com/lobehub/lobe-icons
CDN: https://unpkg.com/@lobehub/icons-static-png@2.12.0/light/
See LICENSE.lobe-icons. Logos identify their respective products.

AgentIcons.swift embeds these assets so installed helpers do not require external files or network access.

OpenCode artwork replaced with the wordmark supplied by the user on 2026-11-23.
Janus icon is embedded from assets/logo.png.

2026-11-24: Claude, DeepSeek and Kimi use the package light/*-color.png brand variants.
Codex maps to chatgpt.png (package light/openai.png, the knot mark), while its display name remains Codex.
Pi retains its supplied monochrome mark; OpenCode retains the user-provided wordmark.
Mirror used: https://cdn.jsdelivr.net/npm/@lobehub/icons-static-png@2.12.0/light/

## Additional Agent logos (2026-11-24)

These are stored assets for future display mappings; downloading an icon does not add a transport adapter or automatically embed it into the helper.

| Agent | File | Variant |
|---|---|---|
| Cursor | cursor.png | mono |
| Copilot | githubcopilot.png | mono |
| Gemini / Gemini CLI | gemini.png | color |
| Qwen / Qwen Code | qwen.png | color |
| Cline | cline.png | mono |
| Goose | goose.png | mono |
| Windsurf | windsurf.png | mono |
| Trae | trae.png | color |
| OpenHands | openhands.png | color |
| Amp | amp.png | color |
| Kiro | kiro.png | color |
| Kilo Code | kilocode.png | mono |

Historical package download URLs and SHA-256 checksums: `catalog.json` (before the official replacements below). Source package uses the existing MIT license above. Names with no verified resource were not replaced by guessed artwork.

## OpenCode theme variants (2026-11-28)

The user-provided raster wordmark is replaced by the official assets:
- `opencode.png`: https://opencode.ai/brand/files/opencode-wordmark-light.png
- `opencode-dark.png`: https://opencode.ai/brand/files/opencode-wordmark-dark.png

Brand guidelines: https://opencode.ai/brand . Both assets are embedded in the native helper and selected using the window appearance. OpenCode marks belong to Anomaly and identify the connected agent; no endorsement is implied.

## Official theme audit (2026-11-28)

Codex deliberately uses the ChatGPT knot / OpenAI Blossom, while the label remains **Codex**. `*-dark.png` means artwork for a dark background. The helper switches only when that verified variant is embedded; colored marks otherwise remain unchanged. No automatic inversion or recoloring is used.

| Product | Official source | Current result |
|---|---|---|
| Codex / ChatGPT | https://openai.com/brand/ ; https://cdn.openai.com/brand/openai-logos.zip | Embedded `chatgpt.png` / `chatgpt-dark.png`, original Black / White Blossom PNGs |
| OpenCode | https://opencode.ai/brand | Embedded official light / dark wordmarks above |
| Kimi | https://www.kimi.com/resources/kimi-brand | Embedded `kimi.png` / `kimi-dark.png`, Logomark Light / Dark PNGs from the linked Kimi logo archive |
| Pi | https://pi.dev/press-kit ; https://pi.dev/logo.svg | Embedded current colored mark for both themes; original `pi.svg` retained |
| Claude | https://claude.com/ | No downloadable official pair confirmed; existing colored asset retained |
| DeepSeek | https://www.deepseek.com/ | No downloadable official pair confirmed; existing colored asset retained |
| Cursor | https://cursor.com/brand | Stored official Cube 2D LIGHT / DARK PNGs; not embedded |
| Windsurf | https://windsurf.com/brand | Stored official black / white symbols as SVG and PNG; not embedded |
| Goose | https://goose-docs.ai/ | Stored site light / dark theme logos; not embedded |
| Cline | https://cline.bot/brand | Official light / dark assets exist; archive download failed TLS connection, existing asset retained |
| Copilot | https://brand.github.com/brand-identity/copilot | Official page retires the robot-head mark; existing historical asset is not embedded or promoted as current artwork |
| Gemini, Qwen, TRAE, OpenHands, Amp, Kiro, Kilo | https://gemini.google/about/ ; https://qwen.ai/ ; https://www.trae.ai/ ; https://www.openhands.dev/ ; https://ampcode.com/ ; https://kiro.dev/ ; https://kilo.ai/ | No downloadable official theme pair confirmed in this audit; existing stored assets retained |

Official SVGs are rasterized without changing paths or colors. Additional stored logos do not add runtime adapters. Official replacements are governed by their respective brand guidelines, not the historical Lobe Icons package license.
