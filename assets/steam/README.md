# Steam artwork

For a non-Steam shortcut to fps-bridge in Steam (Big Picture / Game Mode), and for upload to
SteamGridDB. Pixel art built from the app's emblem (`assets/logo.svg`).

| File | Steam slot | SteamGridDB section |
| --- | --- | --- |
| `grid_vertical_600x900.png` | Library capsule (portrait) | Grids, 600×900 |
| `grid_horizontal_920x430.png` | Wide capsule / recent games | Grids, 920×430 |
| `hero_1920x620.png` | Hero (banner behind the logo) | Heroes, 1920×620 |
| `logo_1280x400.png` | Logo (transparent, over the hero) | Logos |
| `icon_256.png`, `icon_512.png` | Icon | Icons |

On the Deck without SteamGridDB: Steam → the fps-bridge shortcut → Properties shows the icon; the
grid, hero and logo are set by right-clicking each spot in the library page (Manage → Set custom
artwork), or with the Decky plugin SteamGridDB.

Regenerate with `python3 make_art.py ../logo.svg .` and render each SVG with
`rsvg-convert NAME.svg -o NAME.png` (`rsvg-convert -w 256 -h 256 icon_512.svg -o icon_256.png`).
