import atlas from "../assets/shots/atlas.webp";
import atlasSmall from "../assets/shots/atlas-small.webp";
import board from "../assets/shots/board.webp";
import boardSmall from "../assets/shots/board-small.webp";
import control from "../assets/shots/control.webp";
import controlSmall from "../assets/shots/control-small.webp";
import crew from "../assets/shots/crew.webp";
import crewSmall from "../assets/shots/crew-small.webp";
import gate from "../assets/shots/gate.webp";
import gateSmall from "../assets/shots/gate-small.webp";
import guild from "../assets/shots/guild.webp";
import guildSmall from "../assets/shots/guild-small.webp";
import hero from "../assets/shots/hero.webp";
import heroSmall from "../assets/shots/hero-small.webp";
import review from "../assets/shots/review.webp";
import reviewSmall from "../assets/shots/review-small.webp";
import waterfront from "../assets/shots/waterfront.webp";
import waterfrontSmall from "../assets/shots/waterfront-small.webp";
import type { ShotSource } from "../components/ui/Shot";

const shot = (large: string, small: string, width: number, height: number): ShotSource => ({
  large,
  small,
  width,
  height,
});

/** Images made by scripts/shots.sh. The app window is 1440 × 900 at 2x and Skyport's captures are 3:2. */
export const SHOTS = {
  hero: shot(hero, heroSmall, 2400, 1500),
  crew: shot(crew, crewSmall, 2400, 1500),
  review: shot(review, reviewSmall, 1712, 684),
  control: shot(control, controlSmall, 1712, 1070),
  board: shot(board, boardSmall, 2272, 1048),
  gate: shot(gate, gateSmall, 2400, 1600),
  waterfront: shot(waterfront, waterfrontSmall, 2000, 1333),
  guild: shot(guild, guildSmall, 1600, 1067),
  atlas: shot(atlas, atlasSmall, 1600, 1067),
} as const;
