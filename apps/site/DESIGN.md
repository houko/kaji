# Kaji website design system

The language is adapted from the Gamma analysis in [awesome-design-md](https://github.com/VoltAgent/awesome-design-md) (analysis by getdesign.md, https://getdesign.md/license): a page reads as one trip through a sky, from a starry night through daylight to dusk. It fits Kaji because Skyport, the world inside the app, already uses navy star charts and gold compasses. Only the language is borrowed. Logos, artwork and copy are Kaji's own.

## Colour

Tokens live in `src/styles.css` under `@theme`. Use the tokens, never raw hex values in components.

| Token                    | Value                           | Use                                                                    |
| ------------------------ | ------------------------------- | ---------------------------------------------------------------------- |
| `night-950`, `night-700` | `#04112b`, `#123a86`            | Hero, footer and frames around product images                          |
| `royal`                  | `#0540ad`                       | Primary pills and links on light bands                                 |
| `azure`                  | `#2c88f7`                       | Middle stop of the hero gradient, focus rings on dark                  |
| `ice`, `pale`, `frost`   | `#ebf3fe`, `#d0e6fe`, `#f3f8fe` | Daylight bands and soft fills                                          |
| `ink`, `ink-soft`        | `#002253`, `#44587a`            | Text on light bands. Never pure black                                  |
| `star`                   | `#ffd88a`                       | Kaji's compass gold. Night bands only, for the compass and small marks |

The site has one appearance. Night and day are places on the page, not user themes.

## Type

- Display: Outfit, weight 500–600, tracking -0.02em. Used for `h1`–`h3` only.
- Text: Figtree, weight 450–600.
- Code: the system monospace stack.
- Chinese and Japanese use the system fonts with normal tracking.

Both fonts are self-hosted through Fontsource (SIL Open Font License).

## Shape and depth

- Every button is a pill, 40–52px tall. White pill on night, royal pill on day.
- Product images use `Shot` with `rounded-xl sm:rounded-2xl`, and `shadow-day` on light bands or `shadow-frame` on night bands. Both shadows include the hairline ring. The Star Gate picture is full-bleed and has no frame.
- Bands are full width and flat. Dividers are hairlines.

## Product images

Images are real captures from Kaji's UI scenarios with demo data. Do not draw imitations of the interface. Capture them again when the interface changes, run `scripts/shots.sh`.

## Motion

- The hero compass turns slowly.
- No scroll-triggered fades: content is visible without JavaScript.
- `prefers-reduced-motion` stops all of it.
