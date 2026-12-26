// A mod shows each player an interface written with JSX:
//
//   import { show } from 'modlock'
//
//   show(player, (
//     <panel style={{ flow: 'down', horizontalAlign: 'center', margin: [80, 0, 0, 0] }}>
//       <label style={{ fontSize: 32, bold: true }}>Round {round}</label>
//       <button onPress={(player) => ready(player)}>Ready</button>
//     </panel>
//   ))
//
// The player's game draws each element with a stock panel, so no mod code
// runs there. show sends only the elements that changed since the last call
// for that player, so a mod may call it whenever its state changes, or every
// frame.
//
// Every element takes a style and a hover style, which the game draws while
// the pointer is over it and animates to when the style has a transition. A
// tooltip and a hover sound show and play on the same hover; a button plays
// its sound when pressed. A hero element shows one of the game's pictures of
// a hero, such as <hero hero={player.hero} look="small" />.
//
// An element's enter style is where its panel starts when it first shows,
// and its exit style where it goes as it leaves; its transition eases each
// way, so <panel style={{ opacity: 1, transition: { seconds: 0.2 } }}
// enter={{ opacity: 0 }}> fades in. A cycle swings an element to another style
// and back while it shows, as a pulse or a blink.
//
// Inputs take a value from the player and call onChange with the player and
// the value the host checked: <entry> a line of text, <slider> a number in its
// range, <toggle> on or off, <dropdown> the index of an option, and <range>
// every handle's value once the player lets one go. The value the mod draws
// is the truth; the player's edit shows until the mod's next value for that
// input differs from its last.
//
// A list scrolls rows far more numerous than an interface's nodes may be,
// such as a leaderboard of every player. Each row is drawn from the row
// template, whose text, images and variables name the row's fields as
// "{field}"; the host holds the rows and the player's game builds panels only
// for the rows in view:
//
//   <list style={{ height: 400 }} rowHeight={32}
//     row={<label>{'{name}: {score}'}</label>}
//     rows={players.map((p) => ({ key: p.id, rank: -p.score,
//       fields: { name: p.name, score: String(p.score) } }))} />
//
// Each draw compares every row with those the player holds and sends only the
// rows added, changed and removed.
//
// A label with a token shows the game's own text in the player's language,
// such as <label token="#Citadel_HeroName_Haze" />, and an avatar shows a
// player's Steam picture: <avatar steamId={info.steamId} />.
//
// A layout element loads a layout from the mod's content addon, such as
// <layout src="shop.xml" data={stock} />. Its script runs in the player's
// game, so only a host that has reviewed the mod's content loads it; elsewhere
// it draws nothing. The script includes the Panorama library
// scripts/modlock/layout.js and reads data with Modlock.data. It presses
// back with Modlock.press('buy', { item: 'boots' }), which runs the element's
// onAction with the player who pressed, the action and the payload:
// <layout src="shop.xml" onAction={(player, action, payload) => ...} />.
//
// route sends a player a named JSON value that every layout of the mod reads
// with Modlock.route, wherever it sits in the tree, such as
// route(player, 'scores', { red: 3, blue: 1 }). The value stays until the
// next call; undefined removes it.
//
// toast shows a player a short notice at the lower left, above the game's
// health and stats, which fades after a few seconds; a mod answers a command
// or refuses one with it.
//
// hideHud hides parts of the game's own HUD from a player, such as their
// health bar or the notice for each boon, until the mod lists them no more,
// hides the player's interface, or stops. hideHudForAll hides parts from
// every player, those who join later included, on top of each player's own. Modlock gives them back on its own
// when the player leaves, by the menu, to the hideout or with a server that
// goes away, so a mod has nothing to clean up.
//
// uiSound plays one of the game's sound events, such as
// 'UI.ItemDraft.Start', in one player's game alone, once, with or without a
// hero on the map; { seconds } cuts it after that long. A player who leaves
// hears what was playing stop.
//
// sheet adds a style sheet from the mod's content addon to every interface
// the mod shows, such as sheet('hud.css') for content/styles/hud.css, and an
// element's class names the sheet's classes:
//
//   <label class={leading ? 'Score Leading' : 'Score'}>{score}</label>
//
// A sheet styles only the mod's own panels, a later sheet wins over an
// earlier one, and an element's style wins over both. A class change runs the
// sheet's transitions. Sheets load where layouts do; elsewhere the elements
// draw with their own styles.

import { itemId } from './item-id.js'
import {
  type AbilityRow as WireAbilityRow,
  type Change,
  type Cue,
  type Timeline as WireTimeline,
  TimelineClock,
  Frame,
  HudPart as WireHudPart,
  Kind,
  type Node,
  UiRequest,
} from '../../src/wasm/ui/ui.pb.js'
import { chatLines, expireChat, forgetChat, hearChat } from './chat.js'
import { forgetSpeakers, speakers, speakersChanged } from './speakers.js'
import { heroes } from './heroes.js'
import {
  type ChatEvent,
  type GameAction,
  type Player,
  readField,
  type UiDocumentEvent,
  type UiActionEvent,
  type UiOverlayEvent,
  type UiPlacementEvent,
  type UiWindowEvent,
  type RangeEvent,
  type Wheel,
} from './host.gen.js'
import { callKeep } from './host.js'
import { isRouteName, isSheetPath } from './rules.gen.js'
import { players } from './players.js'

export * from './ui/element.js'
export * from './ui/types.gen.js'
export { Fragment, jsx, jsxs } from './ui/jsx.js'
import {
  diff,
  type Handlers,
  type Layer,
  layers,
  type ListWindow,
  type Part,
  type Screen,
} from './ui/diff.js'
import type {
  AbilityBarHandler,
  AbilityRow,
  ActionHandler,
  Child,
  OverlayHandler,
  PlacementHandler,
  Timeline,
} from './ui/element.js'
import { gameActions, hudParts, wireTimelineStep } from './ui/encode.gen.js'
import { jsx } from './ui/jsx.js'
import { entryOf } from './ui/equal.js'
import { defaultWindow, fillList, maxWindow } from './ui/list.js'
import { isElement } from './ui/value.js'
import { Layout, place } from './ui/tree.js'
import type { HudPart, Style } from './ui/types.gen.js'
import { useDenseUiRecords as setDenseUiRecords } from './ui/value.js'

/**
 * useDenseUiRecords makes the interface build each node and style record with
 * every field present, as it once did, instead of only the fields set. The
 * screens and the bytes sent do not change; only the cost of building and
 * encoding them does, so this exists to compare the two and to step back.
 */
export function useDenseUiRecords(dense: boolean): void {
  setDenseUiRecords(dense)
}

/**
 * show replaces the interface the mod shows player with root. A player who
 * left and a mod that restarted show nothing until the next call. An element
 * shown again at the same place with the same type, key and props reuses what
 * it laid out last time without laying it out again, whether the mod kept the
 * element or built it anew. Props compare by value, except handlers and
 * objects that are not plain data, which compare by identity; so an element's
 * props must not change after it is shown.
 */
export function show(player: Player, root: Child): boolean {
  return update(player, { root }, ['view'])
}

/**
 * hideHud hides parts of the game's own HUD from player until the next call;
 * an empty list shows them all again.
 */
export function hideHud(player: Player, parts: readonly HudPart[]): boolean {
  return update(player, { hud: parts })
}

/**
 * hideHudForAll hides parts of the game's own HUD from every player, now and
 * as each joins, until the next call; an empty list shows them all again. A
 * player's own hideHud list adds to it.
 */
export function hideHudForAll(parts: readonly HudPart[]): void {
  everyoneHud = parts
  drawAll([])
}

/**
 * freeCursor shows player's mouse cursor while free is true, so they can click
 * the mod's panels, such as a pick screen, without holding Tab. Passing false
 * puts the cursor away and gives the mouse back to aiming. While the cursor is
 * up, a click on one of the mod's panels goes to that panel, and the hero does
 * not shoot. A click anywhere else fires the weapon, and the camera and
 * movement keep working. If the player should not shoot while the screen is up,
 * block the fire buttons with player.blockInput, and release them when the
 * screen hides. Blocking cannot stop the camera turning or the hero walking,
 * because the game reads those from the mouse and movement axes, not from the
 * buttons. The player can also put the cursor away with the game's own keys. It
 * then stays away when the mod draws a new screen, until the next call with
 * true shows it again.
 */
export function freeCursor(player: Player, free: boolean): boolean {
  const { asks } = view(player)
  return update(player, { cursor: free, asks: free ? asks + 1 : asks })
}

/**
 * abilityBarPresses calls onPress with the slot, 0 to 3, each time player
 * clicks the icon or upgrade pips of an ability on the game's own ability bar,
 * as the game does when it trains one with Tab held; without onPress the
 * clicks stop reaching the mod. The game answers a click from the hero's own
 * abilities, and sends nothing for an ability replaceAbility gave, so a mod
 * that replaces abilities answers here, with trainAbility. A click the game
 * answers itself, with upgrade_ability, reaches the mod both ways. Clicks
 * reach the mod only while its screen holds the player's HUD: a player who
 * left, or whose session ended, sends none.
 */
export function abilityBarPresses(
  player: Player,
  onPress?: AbilityBarHandler,
): boolean {
  return update(player, { bar: onPress && { handler: onPress } })
}

/**
 * followAction calls onPhase with each phase of action, a game action such as
 * 'scoreboard' or 'extraInfo', each time player uses it, on whichever key they bound it to:
 * 'pressed' once, then 'released' or 'cancelled' once. The game still does
 * what the action does. A press made while a stock overlay, such as chat, the
 * shop or the escape menu, has the player's input reports nothing, and one
 * held as such an overlay opens is cancelled. Without onPhase the mod stops
 * following. Actions reach the mod only while its screen holds the player's
 * HUD.
 */
export function followAction(
  player: Player,
  action: GameAction,
  onPhase?: ActionHandler,
): boolean {
  const actions = new Map(view(player).actions)
  if (onPhase) {
    actions.set(action, { handler: onPhase })
  } else {
    actions.delete(action)
  }
  return update(player, { actions })
}

/** acted runs the handler of the game action a player used. */
export function acted(event: UiActionEvent): void {
  const { player, action, phase } = event
  if (action === undefined || phase === undefined) {
    return
  }
  views.get(player.slot)?.actions.get(action)?.handler(player, phase)
}

/**
 * followOverlay calls onChange with the stock overlay, such as 'chat', 'shop'
 * or 'escapeMenu', that holds player's input: first the current one, then
 * each time a different one takes it, or 'none' as the game gets it back.
 * When several are open it names the first of chat, the shop, the build
 * editor, the item draft, a popup and the escape menu. Without onChange the
 * mod stops following.
 */
export function followOverlay(
  player: Player,
  onChange?: OverlayHandler,
): boolean {
  return update(player, { overlay: onChange && { handler: onChange } })
}

/** overlaid runs the handler of the mod that follows a player's overlays. */
export function overlaid(event: UiOverlayEvent): void {
  const { player, overlay } = event
  views.get(player.slot)?.overlay?.handler(player, overlay ?? 'none')
}

/**
 * followPlacement calls onPlace with where player's screen places the
 * interface: the whole placement first, then again each time any part of it
 * moves, such as when the player changes resolution or an element's layout
 * settles. Elements that share a measure report one box. Without onPlace the
 * mod stops following.
 */
export function followPlacement(
  player: Player,
  onPlace?: PlacementHandler,
): boolean {
  return update(player, { placement: onPlace && { handler: onPlace } })
}

/**
 * inHudFrame draws player's interface inside the HUD's frame instead of the
 * whole screen. The frame is the screen itself, except on a screen wider
 * than 16:9 where the player keeps the HUD in its middle 16:9, so an
 * interface aligned to the frame's edges lines up with the game's HUD.
 */
export function inHudFrame(player: Player, on: boolean): boolean {
  return update(player, { hudFrame: on })
}

/**
 * overShop keeps player's interface visible and clickable while the player
 * has the stock shop open, in a client that otherwise hides interfaces under
 * it. It covers the whole interface, so show only what belongs beside the
 * shop while followOverlay reports 'shop'. The escape menu and popups still
 * hide it.
 */
export function overShop(player: Player, on: boolean): boolean {
  return update(player, { overShop: on })
}

/** placed runs the handler of the mod that follows a player's placement. */
export function placed(event: UiPlacementEvent): void {
  const { player, screen, hud, measured } = event
  views.get(player.slot)?.placement?.handler(player, {
    screen,
    hud,
    measured: new Map(measured.map(({ name, bounds }) => [name, bounds])),
  })
}

/**
 * abilityDisplay shows viewer each row's abilities in place of the ones the
 * game shows for that player's hero: on the player's row of the game's Tab
 * screen, and for viewer's own row on viewer's ability bar too, in the game's
 * frame, ring and pips, with the game's ability window over each. The game
 * draws these from the hero's standard abilities, so one replaceAbility gave
 * shows as the ability it replaced. Without rows the game's own come back,
 * as they do when viewer leaves or the session ends. Rows match the Tab
 * screen's by the player's name and else by the hero's, which a bot's row
 * shows, so each row's player should have a hero.
 */
export function abilityDisplay(
  viewer: Player,
  rows: readonly AbilityRow[] = [],
): boolean {
  return update(viewer, { display: rows.slice(0, 64) })
}

/**
 * displayRows puts rows on the wire for viewer, with each player's name and
 * hero as the Tab screen shows them now.
 */
function displayRows(
  viewer: Player,
  rows: readonly AbilityRow[],
): WireAbilityRow[] {
  // Read the names once, and each hero's class from its id.
  if (rows.length === 0) return []
  const names = new Map(players().map((c) => [c.player.slot, c.name]))
  return rows.map((row) => {
    const hero = row.player.pawn()?.hero
    return {
      player: row.player.slot,
      // A Steam name is at most 32 characters, within the host's 128 bytes.
      name: (names.get(row.player.slot) ?? '').slice(0, 32),
      hero: heroes.find((each) => each.id === hero)?.name ?? '',
      own: row.player.slot === viewer.slot,
      abilities: row.abilities.slice(0, 4).map((shown) => ({
        ability: shown?.name ? itemId(shown.name) : 0,
        image: shown?.image ?? '',
        upgrades: shown?.upgrades ?? 0,
      })),
    }
  })
}

/** abilityBarNode matches the node of a click on the game's ability bar. */
const abilityBarNode = /^ability:([0-3])$/

/**
 * cursorFree reports whether player's mouse cursor is up now, whether the mod
 * freed it with freeCursor or the player freed it with the game's own keys. It
 * is undefined while the player does not have a hero, because the game keeps
 * the cursor's state on the hero.
 */
export function cursorFree(player: Player): boolean | undefined {
  const pawn = player.pawn()
  if (pawn === undefined) return undefined
  return readField(
    pawn.entity,
    'CCitadelPlayer_MovementServices',
    'm_bHasFreeCursor',
    'bool',
  ) as boolean | undefined
}

/**
 * sheet adds the style sheet at path in the mod's content styles directory,
 * such as 'hud.css', to every interface the mod shows, after the sheets added
 * before it. Adding a sheet again changes nothing. A path is letters, digits,
 * '_', '-' and '.' in segments separated by '/', ending in '.css'; another
 * adds nothing and returns false. The build turns an import of a sheet, such
 * as import './content/styles/hud.css', into this call.
 */
export function sheet(path: string): boolean {
  // Refuse a path the renderer cannot load, and keep a sheet added before.
  if (!isSheetPath(path)) {
    return false
  }
  if (sheets.includes(path)) {
    return true
  }

  // Redraw every interface with the new sheet.
  sheets.push(path)
  for (const current of views.values()) {
    draw(current.player, [])
  }
  return true
}

/** sheets lists the mod's style sheets, in the order the mod added them. */
const sheets: string[] = []

/**
 * route sends player value under name, for every layout of the mod to read
 * with Modlock.route, until the next call; undefined removes it. A name is
 * letters, digits, '_', '-' and '.', and the value is anything JSON.stringify
 * takes. A route with another name, or a value JSON cannot hold, sends nothing
 * and returns false.
 */
export function route(player: Player, name: string, value: unknown): boolean {
  // Refuse a name no attribute can carry and a value JSON cannot hold.
  const routes = new Map(view(player).routes)
  const encoded = value === undefined ? undefined : JSON.stringify(value)
  if (!isRouteName(name) || (value !== undefined && encoded === undefined)) {
    return false
  }

  // Store the value, or forget the route, and redraw.
  if (encoded === undefined) {
    routes.delete(name)
  } else {
    routes.set(name, encoded)
  }
  return update(player, { routes }, ['routes'])
}

/**
 * hide removes the interface, the routes and the notices the mod shows
 * player. What the mod shows every player, such as hideHudForAll's parts,
 * stays, and so do followOverlay and followPlacement, which end only through
 * their own calls.
 */
export function hide(player: Player): boolean {
  // Forget the view, keeping only its follows.
  const { overlay, placement } = view(player)
  views.delete(player.slot)
  screens.delete(player.slot)
  if (overlay || placement) {
    views.set(player.slot, { ...view(player), overlay, placement })
  }

  // Reset the screen, then redraw a root that still has something to carry.
  if (!send(player.slot, { reset: true })) return false
  return (everyoneHud.length === 0 && !overlay && !placement) || draw(player)
}

/**
 * joined draws what the mod shows every player for a player who joined,
 * such as hideHudForAll's parts.
 */
export function joined(player: Player): void {
  if (everyoneHud.length !== 0) draw(player)
}

/**
 * away forgets the screen of a player whose client disconnected, since the
 * client lost it; returned sends it whole again when they come back. What
 * the mod shows them, such as their notices, stays.
 */
export function away(player: Player): void {
  screens.delete(player.slot)
}

/** returned draws the whole screen of a player who came back. */
export function returned(player: Player): void {
  draw(player)
}

/**
 * left forgets what the mod showed the player who left, so the next person
 * in the slot starts with nothing of theirs, and takes down their chat line.
 */
export function left(player: Player): void {
  // Forget everything kept for the player, then their chat line.
  views.delete(player.slot)
  screens.delete(player.slot)
  windows.delete(player.slot)
  forgetSpeakers(player.slot)
  if (forgetChat(player.slot)) drawAll(['chat'])
}

/** heard shows a chat line to every player who may read it, if the mod shows chat lines. */
export function heard(line: ChatEvent): void {
  if (hearChat(line, now)) drawAll(['chat'])
}

/**
 * toast shows player text in a notice at the lower left for seconds.
 * Notices stack, newest last, slide in, and fade as they expire.
 */
export function toast(player: Player, text: string, seconds = 4): boolean {
  const notice = { id: nextNotice++, text, until: now + seconds }
  const notices = [...view(player).notices, notice].slice(-maxNotices)
  return update(player, { notices }, ['notices'])
}

/**
 * uiSound plays the game's sound event sound, such as 'UI.ItemDraft.Start', in
 * player's game alone, once; seconds cuts it after that long, keeping only its
 * start. It plays with the next screen the player reads, and not at all if
 * the player reads it only after the mod's next few sounds. playTimeline
 * times a run of sounds, such as a wheel's ticks.
 */
export function uiSound(
  player: Player,
  sound: string,
  options: { readonly seconds?: number } = {},
): boolean {
  const cue = { number: nextCue++, sound, seconds: options.seconds ?? 0 }
  return update(player, {
    cues: [...view(player).cues, cue].slice(-maxCues),
  })
}

/**
 * playTimeline starts timeline id in player's interface, or starts it again
 * from its start, taking back the looks its last run gave. A finished
 * timeline keeps its last looks until it is played again or cancelled. A
 * renderer that reloads mid-run shows the run's last looks and plays none of
 * its sounds.
 */
export function playTimeline(
  player: Player,
  id: string,
  timeline: Timeline,
): boolean {
  const wire: WireTimeline = {
    id,
    run: nextRun++,
    clock: timeline.clock === 'game' ? TimelineClock.GAME : TimelineClock.WALL,
    steps: timeline.steps.map(wireTimelineStep),
  }
  return update(player, {
    timelines: new Map(view(player).timelines).set(id, wire),
  })
}

/**
 * cancelTimeline stops timeline id in player's interface, taking back its
 * looks and playing none of its sounds still to come.
 */
export function cancelTimeline(player: Player, id: string): boolean {
  // Drop the timeline from the root; one already gone needs no draw.
  const timelines = new Map(view(player).timelines)
  return !timelines.delete(id) || update(player, { timelines })
}

/**
 * press runs the handler of the button the player pressed, or, for a press
 * with an action, the handler of the layout whose script sent it, with the
 * payload's JSON, undefined for none or for text JSON cannot read.
 */
export function press(
  player: Player,
  node: string,
  action = '',
  payload = '',
): void {
  // A press with an action came from a layout's bound panel or its script,
  // not a button.
  if (action !== '') {
    const handlers = handlersOf(player, node)
    const bound = handlers?.bound?.get(action)
    if (bound) {
      bound.handler(player)
      return
    }
    handlers?.action?.handler(player, action, parsed(payload))
    return
  }

  // A click on the game's ability bar names its slot, which no button's id
  // does.
  const bar = abilityBarNode.exec(node)
  if (bar) {
    views.get(player.slot)?.bar?.handler(player, Number(bar[1]))
    return
  }
  handlersOf(player, node)?.press?.handler(player)
}

/** parsed reads a payload's JSON, or undefined for none or for other text. */
function parsed(payload: string): unknown {
  try {
    return JSON.parse(payload) as unknown
  } catch {
    return undefined
  }
}

/**
 * change runs the handler of the input the player changed, with its value as
 * the host checked it.
 */
export function change(
  player: Player,
  node: string,
  value: string | number | boolean | Wheel | RangeEvent | undefined,
): void {
  if (typeof value === 'object' && value !== null && 'delta' in value) {
    handlersOf(player, node)?.wheel?.handler(player, value)
    return
  }
  handlersOf(player, node)?.change?.handler(player, value)
}

/**
 * submitted runs the handler of the document input whose submission ended,
 * with the whole document or why it failed.
 */
export function submitted(event: UiDocumentEvent): void {
  const handlers = handlersOf(event.player, event.node)?.document
  const result = event.result
  if (!handlers || !result) return
  if ('text' in result) handlers.submit(event.player, result.text)
  else handlers.fail?.(event.player, result.reason)
}

/**
 * tick advances the clock to the frame at seconds and fades expiring notices.
 * It redraws a player only on the frame one of their notices expires, since
 * the renderer animates the fade itself; a frame with no expiry renders
 * nothing.
 */
export function tick(seconds: number): void {
  // Advance the clock, noting a new second, and take down expired lines.
  const second = Math.floor(seconds) !== Math.floor(now)
  now = seconds
  if (expireChat(now)) drawAll(['chat'])

  // Once a second, draw the speaking stack again for each viewer whose rows
  // look different: a player joined, left, picked a hero or changed side.
  if (second) {
    for (const { player, away } of players()) {
      if (!away && speakersChanged(player)) draw(player, ['voice'])
    }
  }
  for (const current of views.values()) {
    if (!current.notices.some((notice) => notice.until <= now)) {
      continue
    }
    current.notices = current.notices.filter((notice) => notice.until > now)
    draw(current.player, ['notices'])
  }
}

/** View is what the mod shows one player: its interface and its notices. */
interface View {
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
  notices: readonly Notice[]
}

/** Notice is one toast, shown until the game clock passes until. */
interface Notice {
  readonly id: number
  readonly text: string
  readonly until: number
}

/** views holds what the mod shows each player, by slot. */
const views = new Map<number, View>()

/** everyoneHud is the parts of the game's HUD hidden from every player. */
let everyoneHud: readonly HudPart[] = []

/** now is the game clock at the last frame, in seconds. */
let now = 0

/** nextNotice numbers the next notice, which keys it in the stack. */
let nextNotice = 0

/** nextCue numbers the next sound, so the renderer plays each once. */
let nextCue = 1

/** nextRun numbers the next timeline run, so each play is a new run. */
let nextRun = 1

/**
 * maxCues is how many sounds the root keeps, so a player whose screens come
 * slower than the mod plays sounds misses none of the last few.
 */
const maxCues = 8

/** maxNotices bounds the stack; a newer notice pushes out the oldest. */
const maxNotices = 4

/** noticeMotion slides a notice in from the left and fades it out when it expires. */
const noticeMotion = {
  enter: { opacity: 0, translate: [-16, 0] },
  exit: { opacity: 0 },
  transition: { seconds: 0.25, easing: 'out' },
} as const

/** view returns what the mod shows player, or an empty view. */
function view(player: Player): View {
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
      notices: [],
    }
  )
}

/**
 * update replaces parts of what the mod shows player, then draws the root and
 * the changed layers. It makes a new view, so a draw that compares the parts
 * by identity sees each one that changed.
 */
function update(
  player: Player,
  parts: Partial<View>,
  changed: readonly Layer[] = [],
): boolean {
  views.set(player.slot, { ...view(player), ...parts })
  return draw(player, changed)
}

/**
 * draw sends what changed in player's interface: the root, which holds the
 * hidden HUD parts, the cursor, the sheets and the sounds, and the changed
 * layers, laid out again while the others keep the nodes they hold. A player
 * with no screen yet gets every layer.
 */
function draw(player: Player, changed: readonly Layer[] = layers): boolean {
  // Lay out the changed layers against the last screen sent.
  const previous = screens.get(player.slot)
  return commit(
    player,
    previous,
    compose(player, previous, previous ? changed : layers),
  )
}

/**
 * commit sends player the change from previous to next and keeps next as
 * the screen they hold, then drops the windows of lists it no longer shows.
 */
function commit(
  player: Player,
  previous: Screen | undefined,
  next: Screen,
): boolean {
  // Diff the screen the player has against the next one.
  const change = diff(previous, next)

  // Send the change; a failed send means the player may have left, so send
  // the screen whole.
  if (change && !send(player.slot, change)) {
    const whole = compose(player, undefined, layers)
    if (!send(player.slot, diff(undefined, whole)!)) {
      screens.delete(player.slot)
      return false
    }
    screens.set(player.slot, whole)
    forgetWindows(player.slot, whole)
    return true
  }

  // Keep the screen the player now holds.
  screens.set(player.slot, next)
  forgetWindows(player.slot, next)
  return true
}

/** forgetWindows drops slot's windows of lists screen does not hold. */
function forgetWindows(slot: number, screen: Screen): void {
  const held = windows.get(slot)
  if (!held) return
  for (const id of held.keys()) {
    if (![...screen.parts.values()].some((part) => part.lists.has(id))) {
      held.delete(id)
    }
  }
  if (held.size === 0) windows.delete(slot)
}

/**
 * windowed draws the window of a list a player's screen asks for. Only the
 * list's node changes, so the window costs its rows, not the list's.
 */
export function windowed(event: UiWindowEvent): void {
  // Keep the window for the list the player's screen holds.
  const { player, node: id } = event
  const previous = screens.get(player.slot)
  let layer: Layer | undefined
  for (const [name, part] of previous?.parts ?? []) {
    if (part.lists.has(id)) layer = name
  }
  if (!previous || layer === undefined) return
  let held = windows.get(player.slot)
  if (!held) {
    held = new Map()
    windows.set(player.slot, held)
  }
  held.set(id, {
    first: event.first,
    count: Math.min(event.count, maxWindow),
    focus: event.focus,
  })

  // Fill that list again in a copy of its layer, and send the change.
  const part = previous.parts.get(layer)!
  const refilled: Part = {
    ...part,
    nodes: new Map(part.nodes),
    lists: new Map(part.lists),
  }
  fillLists(player.slot, refilled)
  const next: Screen = { ...previous, parts: new Map(previous.parts) }
  next.parts.set(layer, refilled)
  commit(player, previous, next)
}

/**
 * drawAll draws every player in the game, as after a change all of them see,
 * laying out only the changed layers.
 */
function drawAll(changed: readonly Layer[] = layers): void {
  for (const { player, away } of players()) {
    if (!away) draw(player, changed)
  }
}

/**
 * compose builds player's screen from previous, laying out the changed
 * layers and keeping the rest as they were.
 */
function compose(
  player: Player,
  previous: Screen | undefined,
  changed: readonly Layer[],
): Screen {
  // Each changed layer continues the screen's id counter.
  const current = view(player)
  const screen: Screen = {
    parts: new Map(previous?.parts),
    root: { node: {}, encoded: '' },
    next: previous?.next ?? 0,
  }
  for (const layer of changed) {
    const layout = new Layout(previous?.parts.get(layer), screen)
    if (layer === 'routes') {
      screen.parts.set(layer, layout.finishRoutes(current.routes))
      continue
    }
    const root = content(layer, current)
    if (isElement(root) && layout.holds(root, '/')) continue
    const part = layout.finishLayer(place(layout, root, '/'))
    fillLists(player.slot, part)
    screen.parts.set(layer, part)
  }

  // The root is the full-screen panel the layers hang from, and it lists the
  // parts of the game's HUD to hide, whether the cursor is free, the mod's
  // sheets and its last sounds.
  const children: string[] = []
  for (const layer of layers) {
    children.push(...(screen.parts.get(layer)?.top ?? []))
  }
  const root: Node = {
    id: '',
    kind: Kind.PANEL,
    children,
    hideHud: hiddenParts(current.hud),
    freeCursor: current.cursor,
    freeCursorAsks: current.asks,
    sheets: [...sheets],
    cues: [...current.cues],
    timelines: [...current.timelines.values()],
    abilityBarPresses: current.bar !== undefined,
    gameActions: [...current.actions.keys()].map(
      (action) => gameActions[action],
    ),
    followsOverlay: current.overlay !== undefined,
    followsPlacement: current.placement !== undefined,
    frame: current.hudFrame ? Frame.HUD : Frame.SCREEN,
    overShop: current.overShop,
    abilityDisplay: displayRows(player, current.display),
  }

  // Attach the rendered root entry before returning the screen snapshot.
  screen.root = entryOf(root)
  return screen
}

/** content is what a layer of current draws. */
function content(layer: Layer, current: View): Child {
  switch (layer) {
    case 'view':
      return current.root
    case 'chat':
      return chatLines(current.player)
    case 'voice':
      return speakers(current.player)
    case 'notices':
      return current.notices.length !== 0 && notices(current.notices)
    default:
      return undefined
  }
}

/** hiddenParts is the wire list of the parts hidden from every player and in own. */
function hiddenParts(own: readonly HudPart[]): WireHudPart[] {
  const parts: WireHudPart[] = []
  for (const part of everyoneHud) parts.push(hudParts[part])
  for (const part of own) {
    const wire = hudParts[part]
    if (!parts.includes(wire)) parts.push(wire)
  }
  return parts
}

/**
 * notices stacks the notices at the lower left, newest at the bottom, clear of
 * the game's health, weapon and spirit stats and the status icons above them.
 */
function notices(stack: readonly Notice[]): Child {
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
  const labels = stack.map((notice) =>
    jsx(
      'label',
      {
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
      notice.id,
    ),
  )
  return jsx('panel', { style, exit: noticeMotion.exit, children: labels })
}

/** windows holds each player's list windows, by slot and then list id. */
const windows = new Map<number, Map<string, ListWindow>>()

/** screens holds each player's interface by slot. */
const screens = new Map<number, Screen>()

/** partOf finds the layer of slot's screen that holds the node with id. */
function partOf(slot: number, id: string): Part | undefined {
  for (const part of screens.get(slot)?.parts.values() ?? []) {
    if (part.nodes.has(id)) return part
  }
  return undefined
}

/** handlersOf returns the handlers of a node on player's screen. */
function handlersOf(player: Player, node: string): Handlers | undefined {
  return partOf(player.slot, node)?.handlers.get(node)
}

/**
 * fillLists fills each list of part with slot's window of it, and drops the
 * windows of lists the screen no longer holds.
 */
function fillLists(slot: number, part: Part): void {
  const held = windows.get(slot)
  for (const [id, list] of part.lists) {
    const window = held?.get(id) ?? defaultWindow
    const filled = fillList(list, window)
    part.nodes.set(id, filled)
    if (filled !== list.filled) {
      part.lists.set(id, { ...list, window, filled })
    }
  }
}

/** send asks the host to apply change to the player in slot. */
function send(slot: number, change: Change): boolean {
  return (
    callKeep('Ui', UiRequest.toBinary({ player: slot, change })) !== undefined
  )
}
