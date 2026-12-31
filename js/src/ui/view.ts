// What the mod shows each player: the interface it drew, and what else it
// asked of their screen.

import type {
  Cue,
  Timeline as WireTimeline,
} from '../../../src/wasm/ui/ui.pb.js'
import type { GameAction, Player } from '../host.gen.js'
import type { Child, UiElement } from './element-types.js'
import type {
  AbilityBarHandler,
  AbilityRow,
  ActionHandler,
  HudPart,
  ItemDisplayOverride,
  MinimapBounds,
  MinimapMarker,
  OverlayHandler,
  PlacementHandler,
  TopBarRow,
} from './screen-types.js'
import type { Style } from './style-types.js'

/** View is what the mod shows one player: its interface and its notices. */
export interface View {
  readonly player: Player
  readonly root: Child
  readonly hud: readonly HudPart[]
  /** cursor is true while the mod frees the player's mouse cursor. */
  readonly cursor: boolean
  /** asks counts the mod's calls that freed the cursor. */
  readonly asks: number
  /** routes maps each route's name to its value as JSON. */
  readonly routes: ReadonlyMap<string, string>
  /** cues are the last sounds played, which the renderer plays once each. */
  readonly cues: readonly Cue[]
  /** timelines are the timelines the mod plays, by id. */
  readonly timelines: ReadonlyMap<string, WireTimeline>
  /** bar takes clicks on the game's ability bar, while the mod asks for them. */
  readonly bar: { readonly handler: AbilityBarHandler } | undefined
  /** actions takes each phase of the game actions the mod follows. */
  readonly actions: ReadonlyMap<GameAction, { readonly handler: ActionHandler }>
  /** overlay takes each stock overlay change, while the mod follows them. */
  readonly overlay: { readonly handler: OverlayHandler } | undefined
  /** placement takes each placement report, while the mod follows placement. */
  readonly placement: { readonly handler: PlacementHandler } | undefined
  /** hudFrame is true while the interface is drawn in the HUD's frame. */
  readonly hudFrame: boolean
  /** overShop is true while the interface stays up over the stock shop. */
  readonly overShop: boolean
  /** display is the abilities shown on Tab's rows and the ability bar. */
  readonly display: readonly AbilityRow[]
  /** minimapMarkers are the custom markers shown on the game's minimap. */
  readonly minimapMarkers: readonly MinimapMarker[]
  /** minimapBounds overrides the map's world bounds for minimap projection. */
  readonly minimapBounds: MinimapBounds | undefined
  /** topBarDisplay customizes players' portraits and badges on the top bar. */
  readonly topBarDisplay: readonly TopBarRow[]
  /** unsecuredSouls overrides the unsecured-souls readout when defined. */
  readonly unsecuredSouls: number | undefined
  /** itemDisplay overrides base items' icons, names and descriptions. */
  readonly itemDisplay: readonly ItemDisplayOverride[]
  notices: readonly Notice[]
}

/** Notice is one toast, shown until the game clock passes until. */
export interface Notice {
  readonly id: number
  readonly text: string
  readonly until: number
}

/** views holds what the mod shows each player, by slot. */
export const views = new Map<number, View>()

/**
 * everyone is what the mod shows every player: the parts of the game's HUD it
 * hides, and its style sheets, in the order the mod added them.
 */
export const everyone: { hud: readonly HudPart[]; readonly sheets: string[] } =
  {
    hud: [],
    sheets: [],
  }

/** view returns what the mod shows player, or an empty view. */
export function view(player: Player): View {
  return (
    views.get(player.slot) ?? {
      player,
      root: undefined,
      hud: [],
      cursor: false,
      asks: 0,
      routes: new Map(),
      cues: [],
      timelines: new Map(),
      bar: undefined,
      actions: new Map(),
      overlay: undefined,
      placement: undefined,
      hudFrame: false,
      overShop: false,
      display: [],
      minimapMarkers: [],
      minimapBounds: undefined,
      topBarDisplay: [],
      unsecuredSouls: undefined,
      itemDisplay: [],
      notices: [],
    }
  )
}

/** noticeMotion slides a notice in from the left and fades it out when it expires. */
const noticeMotion = {
  enter: { opacity: 0, translate: [-16, 0] },
  exit: { opacity: 0 },
  transition: { seconds: 0.25, easing: 'out' },
} as const

/**
 * notices stacks the notices at the lower left, newest at the bottom, clear of
 * the game's health, weapon and spirit stats and the status icons above them.
 */
export function notices(stack: readonly Notice[]): Child {
  // The stack fades with its last notice.
  const style: Style = {
    width: 'fit',
    height: 'fit',
    flow: 'down',
    horizontalAlign: 'left',
    verticalAlign: 'bottom',
    margin: [0, 0, 340, 24],
    transition: noticeMotion.transition,
  }
  const labels = stack.map((notice): UiElement => ({
    type: 'label',
    key: String(notice.id),
    props: {
      style: {
        horizontalAlign: 'left',
        margin: [4, 0, 0, 0],
        padding: [5, 10],
        background: '#101418d8',
        color: '#f2f2f2',
        fontSize: 16,
        borderRadius: 4,
        transition: noticeMotion.transition,
      },
      enter: noticeMotion.enter,
      exit: noticeMotion.exit,
      children: notice.text,
    },
  }))
  return {
    type: 'panel',
    props: { style, exit: noticeMotion.exit, children: labels },
  }
}
