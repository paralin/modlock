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
  type Binding as BindingNode,
  type Change,
  type Cue,
  type Timeline as WireTimeline,
  TimelineClock,
  Frame,
  HudPart as WireHudPart,
  Kind,
  MenuMode,
  type Node,
  type Row,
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
  type DocumentFailure,
  type RangeEvent,
  type Wheel,
} from './host.gen.js'
import { call } from './host.js'
import { connection, players } from './players.js'

export * from './ui/types.js'
export { useDenseUiRecords } from './ui/wire.js'
import type {
  AbilityBarHandler,
  AbilityRow,
  ActionHandler,
  Binding,
  OverlayHandler,
  PlacementHandler,
  Timeline,
  ChangeHandler,
  Child,
  Component,
  HudPart,
  LayoutPressHandler,
  Props,
  Style,
  UiElement,
} from './ui/types.js'
import { diff, type Layer, layers } from './ui/diff.js'
import { listRows, type Rows } from './ui/list.js'
import {
  classes,
  clock,
  focus,
  isElement,
  isList,
  text,
  cycle,
  denseRecords,
  gameActions,
  hudParts,
  looks,
  scaling,
  variables,
  wireStyle,
} from './ui/wire.js'

/**
 * jsx builds one element, rendering a component in place; the TypeScript
 * compiler calls it for JSX.
 */
export function jsx(
  type: string | Component<Props>,
  props: Props,
  key?: string | number,
): UiElement {
  const named = key === undefined ? undefined : String(key)
  if (typeof type === 'function') {
    return { type: fragment, props: { children: type(props) }, key: named }
  }
  return { type, props, key: named }
}

/** fragment is the type of a component's element. */
const fragment = 'fragment'

/** jsxs builds an element with several children, as jsx does. */
export const jsxs = jsx

/** Fragment groups children without a panel of its own. */
export function Fragment(props: { children?: Child }): Child {
  return props.children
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
  views.set(player.slot, { ...view(player), root })
  return draw(player, ['view'])
}

/**
 * hideHud hides parts of the game's own HUD from player until the next call;
 * an empty list shows them all again.
 */
export function hideHud(player: Player, parts: readonly HudPart[]): boolean {
  views.set(player.slot, { ...view(player), hud: parts })
  return draw(player, [])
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
  const current = view(player)
  views.set(player.slot, {
    ...current,
    cursor: free,
    asks: free ? current.asks + 1 : current.asks,
  })
  return draw(player, [])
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
  views.set(player.slot, {
    ...view(player),
    bar: onPress ? { handler: onPress } : undefined,
  })
  return draw(player, [])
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
  // Replace the view, so a draw sees the new list of followed actions.
  const current = view(player)
  const actions = new Map(current.actions)
  if (onPhase) {
    actions.set(action, { handler: onPhase })
  } else {
    actions.delete(action)
  }
  views.set(player.slot, { ...current, actions })
  return draw(player, [])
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
  // Replace the view, so a draw sees whether the root follows overlays.
  const current = view(player)
  views.set(player.slot, {
    ...current,
    overlay: onChange && { handler: onChange },
  })
  return draw(player, [])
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
  // Replace the view, so a draw sees whether the root follows placement.
  const current = view(player)
  views.set(player.slot, {
    ...current,
    placement: onPlace && { handler: onPlace },
  })
  return draw(player, [])
}

/**
 * inHudFrame draws player's interface inside the HUD's frame instead of the
 * whole screen. The frame is the screen itself, except on a screen wider
 * than 16:9 where the player keeps the HUD in its middle 16:9, so an
 * interface aligned to the frame's edges lines up with the game's HUD.
 */
export function inHudFrame(player: Player, on: boolean): boolean {
  const current = view(player)
  views.set(player.slot, { ...current, hudFrame: on })
  return draw(player, [])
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
  views.set(viewer.slot, { ...view(viewer), display: rows.slice(0, 64) })
  return draw(viewer, [])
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
  if (
    !path.endsWith('.css') ||
    !path.split('/').every((part) => sheetPart.test(part) && part !== '..')
  ) {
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

/** sheetPart matches one segment of a sheet's path. */
const sheetPart = /^[\w.-]+$/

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
  if (!routeName.test(name) || (value !== undefined && encoded === undefined)) {
    return false
  }

  // Store the value, or forget the route, and redraw.
  if (encoded === undefined) {
    routes.delete(name)
  } else {
    routes.set(name, encoded)
  }
  views.set(player.slot, { ...view(player), routes })
  return draw(player, ['routes'])
}

/** routeName matches the name of a route, as the renderer accepts it. */
const routeName = /^[\w.-]+$/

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
  const current = view(player)
  const notice = { id: nextNotice++, text, until: now + seconds }
  views.set(player.slot, {
    ...current,
    notices: [...current.notices, notice].slice(-maxNotices),
  })
  return draw(player, ['notices'])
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
  const current = view(player)
  const cue = {
    number: nextCue++,
    sound,
    seconds: options.seconds ?? 0,
  }
  views.set(player.slot, {
    ...current,
    cues: [...current.cues, cue].slice(-maxCues),
  })
  return draw(player, [])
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
  const current = view(player)
  const wire: WireTimeline = {
    id,
    run: nextRun++,
    clock: timeline.clock === 'game' ? TimelineClock.GAME : TimelineClock.WALL,
    steps: timeline.steps.map((step) => ({
      at: step.at,
      measure: step.measure ?? '',
      classes: classes(step.class),
      style: wireStyle(step.style),
      sound: step.sound ?? '',
      seconds: step.seconds ?? 0,
    })),
  }
  views.set(player.slot, {
    ...current,
    timelines: new Map(current.timelines).set(id, wire),
  })
  return draw(player, [])
}

/**
 * cancelTimeline stops timeline id in player's interface, taking back its
 * looks and playing none of its sounds still to come.
 */
export function cancelTimeline(player: Player, id: string): boolean {
  // Drop the timeline from the root; one already gone needs no draw.
  const current = view(player)
  if (!current.timelines.has(id)) {
    return true
  }
  const timelines = new Map(current.timelines)
  timelines.delete(id)
  views.set(player.slot, { ...current, timelines })
  return draw(player, [])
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
    const handlers = partOf(player.slot, node)?.handlers.get(node)
    const bound = handlers?.bound?.get(action)
    if (bound) {
      bound.handler(player)
      return
    }
    const pressed = handlers?.action
    if (pressed) {
      let value: unknown = undefined
      try {
        value = payload === '' ? undefined : (JSON.parse(payload) as unknown)
      } catch {
        value = undefined
      }
      pressed.handler(player, action, value)
    }
    return
  }

  // A click on the game's ability bar names its slot, which no button's id
  // does.
  const bar = abilityBarNode.exec(node)
  if (bar) {
    views.get(player.slot)?.bar?.handler(player, Number(bar[1]))
    return
  }
  const pressed = partOf(player.slot, node)?.handlers.get(node)?.press
  if (pressed) {
    pressed.handler(player)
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
    partOf(player.slot, node)?.handlers.get(node)?.wheel?.handler(player, value)
    return
  }
  const changed = partOf(player.slot, node)?.handlers.get(node)?.change
  if (changed) {
    changed.handler(player, value)
  }
}

/**
 * submitted runs the handler of the document input whose submission ended,
 * with the whole document or why it failed.
 */
export function submitted(event: UiDocumentEvent): void {
  const handlers = partOf(event.player.slot, event.node)?.handlers.get(
    event.node,
  )?.document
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
      display: [],
      notices: [],
    }
  )
}

/**
 * Layer names one independent subtree of a player's interface: the mod's
 * own tree, the chat lines, the notices and the routes. Each lays out and
 * diffs alone, so a change to one costs only its own nodes.
 */
/** layers lists every layer, the root's children in drawing order first. */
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
    const part =
      layer === 'routes'
        ? layout.finishRoutes(current.routes)
        : layout.finishLayer(
            player.slot,
            place(layout, content(layer, current), '/'),
          )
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
    abilityDisplay: displayRows(player, current.display),
  }

  // unknown to JSON.stringify, as Part.add explains: scriptc stringifies
  // unknown but not Node's full record type. The root carries no Steam id.
  const value: unknown = root
  screen.root = { node: root, encoded: JSON.stringify(value) }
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
    margin: [0, 0, 260, 24],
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

/**
 * Part is what one layer of a player's interface holds, as the host last
 * accepted it.
 */
interface Part {
  /** nodes maps each node's id to its encoding, to find what changed. */
  readonly nodes: Map<string, NodeEntry>
  /**
   * ids maps each element's place in the tree to its node's id. A place is
   * its parent's place, then "/" for the children, ",index" or ",=key" in an
   * array, and ">" for what a component returned.
   */
  readonly ids: Map<string, string>
  /** handlers maps the id of each node that has a handler to its handlers. */
  readonly handlers: Map<string, Handlers>
  /**
   * placed maps each element's place to the element drawn there and what it
   * laid out, so the same element drawn there again reuses it.
   */
  readonly placed: Map<string, Placed>
  /**
   * lists maps each list's id to its rows and the node they fill, which
   * compose fills with the player's window.
   */
  readonly lists: Map<string, ListState>
  /** top lists the ids of the layer's outermost nodes, the root's children. */
  top: string[]
  /**
   * delta says how the layout that made the part changed base, so diff
   * compares only the nodes it added. diff clears it, since it holds base,
   * and each part holding the one before it would keep every layer the
   * player was ever sent. A part copied before then, as a list's new window
   * copies one, holds a delta whose base is not the part diff compares it
   * against, so diff walks such a part whole.
   */
  delta?: Delta
}

/** NodeEntry is one node and its JSON encoding, to find what changed. */
interface NodeEntry {
  readonly node: Node
  readonly encoded: string
}

/**
 * Delta is how a layout built a part from base: the ids of the nodes it
 * added, encoded anew, and the count of nodes it kept from base unchanged,
 * which tells diff whether base had nodes the part dropped.
 */
interface Delta {
  readonly base: Part | undefined
  readonly added: string[]
  kept: number
}

/**
 * Handlers are one node's handlers, each held in a record since scriptc has
 * no slot for a bare function. Layout fills a node's record while it lays the
 * node out and never changes it after, so a reused node shares its record.
 */
interface Handlers {
  /** press is an enabled button's handler. */
  press?: { readonly handler: (player: Player) => void }
  /** change is an enabled input's handler. */
  change?: { readonly handler: ChangeHandler }
  /** action is a layout's press handler. */
  action?: { readonly handler: LayoutPressHandler }
  /** document is an enabled document input's handlers. */
  document?: DocumentHandlers
  /** wheel is an enabled slider's wheel handler, when it opted in. */
  wheel?: { readonly handler: (player: Player, wheel: Wheel) => void }
  /** bound maps a layout's bound panels to their press handlers. */
  bound?: Map<string, { readonly handler: (player: Player) => void }>
}

/**
 * Rows is one list's rows in order, with each key's place in that order. Of
 * two rows with one key, the last counts.
 */
/**
 * ListState is one list as a layer lays it out: its rows, its node without a
 * window, and the window and node the last fill made, which a fill with the
 * same rows and window reuses.
 */
interface ListState {
  readonly rows: Rows
  readonly node: Node
  readonly window?: ListWindow
  readonly filled?: { readonly node: Node; readonly encoded: string }
}

/**
 * ListWindow is the run of a list's rows a player's screen asks for: the
 * place of the first, how many, and the key of the row with the focus.
 */
interface ListWindow {
  readonly first: number
  readonly count: number
  readonly focus: string
}

/** defaultWindow is what a list shows before the screen asks for a window. */
const defaultWindow: ListWindow = { first: 0, count: 50, focus: '' }

/** maxWindow is the most rows a window holds. */
const maxWindow = 256

/** windows holds each player's list windows, by slot and then list id. */
const windows = new Map<number, Map<string, ListWindow>>()

/**
 * ordered holds the Rows of each rows array a mod drew, so drawing that array
 * again, even after a draw without it, costs nothing however long it is.
 */

/**
 * Placed is what one element laid out in a part, held as the values its
 * reuse copies, so a reused subtree is copied without a lookup.
 */
interface Placed {
  readonly element: UiElement
  /** top lists the ids of the element's outermost nodes, as place returns. */
  readonly top: string[]
  /** placesAt lists the places in the subtree that have an id, and placesId those ids. */
  readonly placesAt: string[]
  readonly placesId: string[]
  /** nodes lists the subtree's nodes as the layout added them. */
  readonly nodes: NodeEntry[]
  /** extras lists the ids of the subtree's nodes with handlers or a list. */
  readonly extras: string[]
  /** elementsAt lists the places of the elements inside the subtree, and elementsRecord their records. */
  readonly elementsAt: string[]
  readonly elementsRecord: Placed[]
}

/** Mark is where a layout's logs ended: places, nodes, extras and elements. */
type Mark = [number, number, number, number]

/** Screen is what one player's interface holds: the root and its layers. */
interface Screen {
  readonly parts: Map<Layer, Part>
  root: { node: Node; encoded: string }
  /** next numbers the next new node in any layer, so an id is never reused. */
  next: number
}

/** screens holds each player's interface by slot. */
const screens = new Map<number, Screen>()

/** partOf finds the layer of slot's screen that holds the node with id. */
/** DocumentHandlers are a document input's handlers for its two outcomes. */
interface DocumentHandlers {
  readonly submit: (player: Player, text: string) => void
  readonly fail?: (player: Player, failure?: DocumentFailure) => void
}

function partOf(slot: number, id: string): Part | undefined {
  for (const part of screens.get(slot)?.parts.values() ?? []) {
    if (part.nodes.has(id)) return part
  }
  return undefined
}

/**
 * Layout holds one layer while place lays it out. The steps are not closures:
 * a closure that calls itself holds itself, and QuickJS frees such a cycle,
 * with the screens it reaches, only in a full collection that walks the mod's
 * whole heap in one frame. place is a function rather than a method because
 * scriptc cannot hold a method that takes a Child as a prototype value.
 */
class Layout {
  private readonly part: Part
  private readonly previous: Part | undefined
  private readonly screen: Screen
  // The logs list, in order, what the layout gave each place, node and
  // element, so an element's subtree is the stretch its placing added and a
  // reused subtree is copied from its record without a lookup. placesAt and
  // placesId run in step, as do elementsAt and elementsRecord; extrasLog
  // holds the ids of the nodes with handlers or a list.
  private readonly placesAt: string[]
  private readonly placesId: string[]
  private readonly nodesLog: NodeEntry[]
  private readonly extrasLog: string[]
  private readonly elementsAt: string[]
  private readonly elementsRecord: Placed[]
  // compared holds each element same compared, with the element it was
  // compared to and the answer, so an element compared while its parent was
  // is not compared again when it is placed: each pair is walked once.
  private readonly compared: Map<
    UiElement,
    { readonly last: UiElement; readonly same: boolean }
  >

  /** The layout keeps previous's ids and numbers new nodes from screen's counter. */
  constructor(previous: Part | undefined, screen: Screen) {
    // Keep what the layout builds against.
    this.previous = previous
    this.screen = screen

    // Start with empty logs and an empty part.
    this.placesAt = []
    this.placesId = []
    this.nodesLog = []
    this.extrasLog = []
    this.elementsAt = []
    this.elementsRecord = []
    this.compared = new Map()
    this.part = {
      nodes: new Map(),
      ids: new Map(),
      handlers: new Map(),
      placed: new Map(),
      lists: new Map(),
      top: [],
      delta: { base: previous, added: [], kept: 0 },
    }
  }

  /** finishRoutes records every route node and returns the built part. */
  finishRoutes(routes: ReadonlyMap<string, string>): Part {
    // A route's id holds a colon, which no element's id does.
    for (const [name, data] of routes) {
      this.add({ id: `route:${name}`, kind: Kind.ROUTE, route: name, data })
    }
    return this.part
  }

  /** finishLayer sets the top-level ids, fills list windows, and returns the built part. */
  finishLayer(slot: number, top: string[]): Part {
    this.part.top = top
    fillLists(slot, this.part)
    return this.part
  }

  /** nodes returns the nodes recorded in this layout's part. */
  nodes(): Node[] {
    return [...this.part.nodes.values()].map(({ node }) => node)
  }

  /** add records a node. */
  add(node: Node): void {
    // Steam id is Node's only bigint. Convert it once instead of calling a
    // replacer for every property of every node and its nested styles. The
    // value is unknown to JSON.stringify, since scriptc stringifies unknown
    // but not Node's full record type.
    const value: unknown =
      node.steamId === undefined
        ? node
        : { ...node, steamId: String(node.steamId) }
    const entry = { node, encoded: JSON.stringify(value) }
    this.part.nodes.set(node.id!, entry)
    this.part.delta!.added.push(node.id!)
    this.nodesLog.push(entry)
  }

  /** handle returns the handlers of the node with id, adding a record. */
  handle(id: string): Handlers {
    let handlers = this.part.handlers.get(id)
    if (!handlers) {
      handlers = {}
      this.part.handlers.set(id, handlers)
      if (!this.part.lists.has(id)) this.extrasLog.push(id)
    }
    return handlers
  }

  /** list records the list the node with id holds. */
  list(id: string, list: ListState): void {
    if (!this.part.handlers.has(id)) this.extrasLog.push(id)
    this.part.lists.set(id, list)
  }

  /**
   * reuse carries over what element laid out at place last time when the
   * previous part drew the same element there, and returns its top ids;
   * otherwise it returns undefined. The copy reads each node, place and
   * element from the record, so it touches each once and encodes none.
   */
  reuse(element: UiElement, place: string): string[] | undefined {
    // Only an element the same as the one drawn at this place is unchanged.
    const previous = this.previous
    const placed = previous?.placed.get(place)
    if (!previous || !placed || !this.same(element, placed.element)) {
      return undefined
    }

    // Carry over its ids, nodes, handlers and lists, and the elements in it.
    const part = this.part
    for (let i = 0; i < placed.placesAt.length; i++) {
      const at = placed.placesAt[i]!
      const id = placed.placesId[i]!
      part.ids.set(at, id)
      this.placesAt.push(at)
      this.placesId.push(id)
    }
    for (const entry of placed.nodes) {
      part.nodes.set(entry.node.id!, entry)
      this.nodesLog.push(entry)
    }
    part.delta!.kept += placed.nodes.length
    for (const id of placed.extras) {
      const handlers = previous.handlers.get(id)
      if (handlers) part.handlers.set(id, handlers)
      const list = previous.lists.get(id)
      if (list) part.lists.set(id, list)
      this.extrasLog.push(id)
    }
    for (let i = 0; i < placed.elementsAt.length; i++) {
      const at = placed.elementsAt[i]!
      const record = placed.elementsRecord[i]!
      part.placed.set(at, record)
      this.elementsAt.push(at)
      this.elementsRecord.push(record)
    }

    // The place now holds element, the object its parent's props hold, so
    // the next draw compares the pair its parent's comparison compares.
    const record = placed.element === element ? placed : { ...placed, element }
    part.placed.set(place, record)
    this.elementsAt.push(place)
    this.elementsRecord.push(record)
    return placed.top
  }

  /**
   * same reports whether next draws what last drew: one type, key and props,
   * compared by value. Since a shown element's props do not change, a mod
   * that builds its tree again each draw reuses every subtree whose props
   * match, as one that keeps the subtree's object does. Handlers and objects
   * that are not plain data match only themselves, so a new handler is always
   * taken. A speaking element never matches another, since its node names
   * the speaker's current connection, which its props do not hold.
   */
  same(next: UiElement, last: UiElement): boolean {
    // The same object matches, and so do elements sharing one props object.
    if (next === last) return true
    if (next.type !== last.type || next.key !== last.key) return false
    if (next.props.speaking !== undefined) return false
    if (next.props === last.props) return true

    // Compare any other pair by value, once.
    const known = this.compared.get(next)
    if (known?.last === last) return known.same
    const same = sameValue(this, next.props, last.props)
    this.compared.set(next, { last, same })
    return same
  }

  /** mark notes where the logs end, before placing an element. */
  mark(): Mark {
    return [
      this.placesAt.length,
      this.nodesLog.length,
      this.extrasLog.length,
      this.elementsAt.length,
    ]
  }

  /** placed records that element, laid out at place since mark, made top. */
  placed(element: UiElement, place: string, mark: Mark, top: string[]): void {
    const record: Placed = {
      element,
      top,
      placesAt: this.placesAt.slice(mark[0]),
      placesId: this.placesId.slice(mark[0]),
      nodes: this.nodesLog.slice(mark[1]),
      extras: this.extrasLog.slice(mark[2]),
      elementsAt: this.elementsAt.slice(mark[3]),
      elementsRecord: this.elementsRecord.slice(mark[3]),
    }
    this.part.placed.set(place, record)
    this.elementsAt.push(place)
    this.elementsRecord.push(record)
  }

  /** id returns the node id for the element at place. */
  id(place: string): string {
    // Keep the id the place had, or number a new node.
    let found = this.previous?.ids.get(place)
    if (found === undefined) {
      found = (this.screen.next++).toString(36)
    }
    this.part.ids.set(place, found)
    this.placesAt.push(place)
    this.placesId.push(found)
    return found
  }
}

/** place lays out child at place in layout and returns its nodes' ids. */
function place(layout: Layout, child: Child, at: string): string[] {
  // Lay out empty values, lists, text, and the fragments components return.
  if (child === null || child === undefined || typeof child === 'boolean') {
    return []
  }
  if (isList(child)) {
    return child.flatMap((item, index) => {
      const key = isElement(item) ? item.key : undefined
      return place(
        layout,
        item,
        key === undefined ? `${at},${index}` : `${at},=${key}`,
      )
    })
  }
  if (!isElement(child)) {
    const node: Node = {
      id: layout.id(at),
      kind: Kind.LABEL,
      text: String(child),
    }
    layout.add(node)
    return [node.id!]
  }

  // Reuse an element drawn there last time, or lay it out and note what it
  // made.
  const reused = layout.reuse(child, at)
  if (reused) return reused
  const mark = layout.mark()
  const top =
    child.type === fragment
      ? place(layout, child.props.children, `${at}>`)
      : intrinsic(layout, child, at)
  layout.placed(child, at, mark, top)
  return top
}

/**
 * sameValue reports whether two prop values are equal: primitives and
 * functions by identity, arrays and plain objects by their entries, and
 * elements through layout.same, which remembers each pair. Any other object,
 * such as a Player, equals only itself.
 */
function sameValue(layout: Layout, a: unknown, b: unknown): boolean {
  // Identical values match; of the rest, only two objects can.
  if (a === b) return true
  if (typeof a !== 'object' || typeof b !== 'object' || !a || !b) return false

  // Arrays match entry by entry.
  if (Array.isArray(a)) {
    if (!Array.isArray(b) || a.length !== b.length) return false
    for (let i = 0; i < a.length; i++) {
      if (!sameValue(layout, a[i], b[i])) return false
    }
    return true
  }

  // Of other objects, only object literals can match. Elements match through
  // the layout.
  if (
    Object.getPrototypeOf(a) !== Object.prototype ||
    Object.getPrototypeOf(b) !== Object.prototype
  ) {
    return false
  }

  // Read the shape through a record, because scriptc checks a cast to
  // UiElement against the type and a style literal has no props.
  const left = a as Record<string, unknown>
  const right = b as Record<string, unknown>
  if (
    typeof left.type === 'string' &&
    typeof right.type === 'string' &&
    typeof left.props === 'object' &&
    typeof right.props === 'object'
  ) {
    return layout.same(a as UiElement, b as UiElement)
  }

  // Other object literals match by their own entries, which QuickJS lists
  // faster with Object.keys than with for-in.
  const names = Object.keys(left)
  if (names.length !== Object.keys(right).length) return false
  for (let i = 0; i < names.length; i++) {
    const name = names[i]!
    if (!sameValue(layout, left[name], right[name])) return false
  }
  return true
}

/** intrinsic lays out an intrinsic element at place in layout. */
function intrinsic(layout: Layout, child: UiElement, at: string): string[] {
  // Build the node's common fields, then its kind's.
  const props = child.props
  const node = denseRecords
    ? denseNode(layout, props, at)
    : sparseNode(layout, props, at)
  switch (child.type) {
    case 'label':
      node.kind = Kind.LABEL
      node.text = text(props.children)
      node.token = props.token
      node.variables = variables(props.variables)
      node.clock = clock(props.clock)
      break
    case 'menu':
      node.kind = Kind.MENU
      node.menu = {
        mode:
          props.mode === 'hold'
            ? MenuMode.HOLD
            : props.mode === 'toggle'
              ? MenuMode.TOGGLE
              : MenuMode.MANUAL,
        openLabel: props.openLabel,
        openRequest: props.openRequest,
        priority: props.priority,
      }
      node.children = place(layout, props.children, `${at}/`)
      break
    case 'menuClose':
      node.kind = Kind.MENU_CLOSE
      node.children = place(layout, props.children, `${at}/`)
      break
    case 'documentInput':
      node.kind = Kind.DOCUMENT_INPUT
      node.documentInput = {
        placeholder: props.placeholder,
        submitLabel: props.submitLabel,
      }
      node.disabled = props.disabled || !props.onSubmit
      if (props.onSubmit && !node.disabled) {
        layout.handle(node.id!).document = {
          submit: props.onSubmit,
          fail: props.onFailure,
        }
      }
      break
    case 'documentOutput':
      node.kind = Kind.DOCUMENT_OUTPUT
      node.documentText = props.text
      break
    case 'avatar':
      node.kind = Kind.AVATAR
      node.steamId = props.steamId
      break
    case 'entry':
    case 'slider':
    case 'toggle':
    case 'dropdown':
    case 'range':
      input(layout, node, child.type, props)
      break
    case 'list':
      node.kind = Kind.LIST
      node.list = {
        rowHeight: props.rowHeight,
        row: template(props.row),
        focusStyle: wireStyle(props.focusStyle),
        selectedStyle: wireStyle(props.selectedStyle),
        selected:
          typeof props.selected === 'string' ? props.selected : undefined,
      }
      layout.list(node.id!, {
        rows: listRows(props.rows ?? []),
        node,
      })
      if (props.onChange) {
        layout.handle(node.id!).change = { handler: props.onChange }
      }
      break
    case 'image':
      node.kind = Kind.IMAGE
      node.image = props.src ?? ''
      node.scaling = scaling(props.scaling)
      break
    case 'hero':
      node.kind = Kind.HERO_IMAGE
      node.hero = props.hero
      node.heroLook = props.look === undefined ? undefined : looks[props.look]
      node.scaling = scaling(props.scaling)
      break
    case 'button':
      node.kind = Kind.BUTTON
      node.sound = props.sound
      node.disabled = props.disabled
      if (props.submits) node.submits = true
      focus(node, props)
      // A disabled button's press runs nothing, whoever sends it.
      if (props.onPress && !props.disabled) {
        layout.handle(node.id!).press = { handler: props.onPress }
      }
      node.children = place(layout, props.children, `${at}/`)
      break
    case 'layout':
      node.kind = Kind.LAYOUT
      node.layout = props.src ?? ''
      node.data =
        props.data === undefined ? '' : (JSON.stringify(props.data) ?? '')
      if (props.onAction) {
        layout.handle(node.id!).action = { handler: props.onAction }
      }
      node.bindings = bindings(layout, node.id!, props.bindings)
      break
    default:
      node.kind = Kind.PANEL
      node.children = place(layout, props.children, `${at}/`)
  }
  layout.add(node)
  return [node.id!]
}

/**
 * template lays row out as a list's row template: its own nodes, the root
 * named "".
 */
function template(row: Child): Node[] {
  // Lay the row out alone, then rename its root.
  const own = new Layout(undefined, {
    parts: new Map(),
    root: { node: {}, encoded: '' },
    next: 0,
  })
  const top = place(own, row, '')
  if (top.length !== 1) return []
  const nodes = own.nodes()
  for (const node of nodes) {
    if (node.id === top[0]) node.id = ''
  }
  return nodes
}

/**
 * fillList returns the list's node with the window of its rows: the window
 * moved back to end at the last row, the list's total, the focused key with
 * its place while the list holds it, and the selected key only while the
 * list holds it. A fill with the rows and window of the last returns it.
 */
function fillList(
  list: ListState,
  window: ListWindow,
): { node: Node; encoded: string } {
  // Reuse the last fill of these rows and this window.
  if (list.filled && list.window === window) return list.filled

  // Clamp the window to the list, ending it at the last row.
  const { order, at } = list.rows
  const total = order.length
  const count = Math.min(window.count, maxWindow, total)
  const first = Math.min(window.first, total - count)

  // Take the window's rows, then the focus and the selection.
  const rows: Row[] = []
  for (let i = first; i < first + count; i++) {
    const { key, fields } = order[i]!
    rows.push({ key, fields })
  }
  const focusAt = window.focus === '' ? undefined : at.get(window.focus)
  const selected = list.node.list!.selected
  const node: Node = {
    ...list.node,
    list: {
      ...list.node.list,
      first,
      total,
      rows,
      focus: window.focus === '' ? undefined : window.focus,
      focusAt,
      selected:
        selected !== undefined && at.has(selected) ? selected : undefined,
    },
  }
  const value: unknown = node
  return { node, encoded: JSON.stringify(value) }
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

/** sparseNode builds a node's common fields, only those props sets. */
function sparseNode(layout: Layout, props: Props, at: string): Node {
  // Name the node and style it.
  const node: Node = { id: layout.id(at) }
  if (props.style !== undefined) node.style = wireStyle(props.style)
  if (props.hover !== undefined) node.hover = wireStyle(props.hover)
  if (props.enter !== undefined) node.enter = wireStyle(props.enter)
  if (props.exit !== undefined) node.exit = wireStyle(props.exit)
  if (props.cycle !== undefined) node.cycle = cycle(props.cycle)
  if (props.class !== undefined) node.classes = classes(props.class)

  // Give it what it shows on hover, the item or ability it names, and
  // whether chat hides it.
  if (props.tooltip !== undefined) node.tooltip = props.tooltip
  if (props.hoverSound !== undefined) node.hoverSound = props.hoverSound
  if (props.measure !== undefined) node.measure = props.measure
  if (props.item) node.item = itemId(props.item)
  if (props.ability?.name) {
    node.ability = itemId(props.ability.name)
    node.abilityPlayer = props.ability.player.slot
  }
  if (props.hideInChat) node.hideInChat = true
  if (props.speaking) node.speaking = speakingName(props.speaking)
  return node
}

/** denseNode builds a node's common fields, every one present (useDenseUiRecords). */
function denseNode(layout: Layout, props: Props, at: string): Node {
  return {
    id: layout.id(at),
    style: wireStyle(props.style),
    hover: wireStyle(props.hover),
    tooltip: props.tooltip,
    item: props.item ? itemId(props.item) : undefined,
    ability: props.ability?.name ? itemId(props.ability.name) : undefined,
    abilityPlayer: props.ability?.name ? props.ability.player.slot : undefined,
    hoverSound: props.hoverSound,
    enter: wireStyle(props.enter),
    exit: wireStyle(props.exit),
    cycle: cycle(props.cycle),
    classes: classes(props.class),
    hideInChat: props.hideInChat || undefined,
    speaking: props.speaking ? speakingName(props.speaking) : undefined,
  }
}

/** input lays out an input of kind from props in node. */
function input(
  layout: Layout,
  node: Node,
  kind: 'entry' | 'slider' | 'toggle' | 'dropdown' | 'range',
  props: Props,
): void {
  // A disabled input's change runs nothing, whoever sends it.
  node.kind = Kind.INPUT
  node.disabled = props.disabled
  focus(node, props)
  if (kind === 'range' && !props.disabled) {
    if (props.onChange || props.onHold || props.onMove) {
      layout.handle(node.id!).change = { handler: held(props) }
    }
  } else if (props.onChange && !props.disabled) {
    layout.handle(node.id!).change = { handler: props.onChange }
  }

  // Each control carries its value and its bounds.
  switch (kind) {
    case 'entry':
      node.input = {
        case: 'textEntry',
        value: {
          text: String(props.value ?? ''),
          placeholder: props.placeholder,
          maxLength: props.maxLength,
        },
      }
      break
    case 'slider':
      if (props.onWheel && !props.disabled) {
        layout.handle(node.id!).wheel = { handler: props.onWheel }
      }
      node.input = {
        case: 'slider',
        value: {
          value: Number(props.value ?? 0),
          min: props.min,
          max: props.max,
          step: props.step,
          wheel: !!props.onWheel && !props.disabled,
        },
      }
      break
    case 'toggle':
      node.text = text(props.children)
      node.input = { case: 'toggle', value: { on: props.on } }
      break
    case 'dropdown':
      node.input = {
        case: 'dropdown',
        value: {
          options: [...(props.options ?? [])],
          selected:
            typeof props.selected === 'number' ? props.selected : undefined,
        },
      }
      break
    case 'range':
      node.input = {
        case: 'range',
        value: {
          handles: (props.handles ?? []).map((handle) => ({
            name: handle.name,
            value: Number(handle.value),
          })),
          min: props.min,
          max: props.max,
          step: props.step,
        },
      }
  }
}

/**
 * bindings encodes a layout's bindings in their panels' order, so a redraw
 * sends the same node, and keeps each bound press's handler among the node's
 * handlers.
 */
function bindings(
  layout: Layout,
  node: string,
  value: Readonly<Record<string, Binding>> | undefined,
): BindingNode[] {
  // Encode each binding, its press as a flag.
  const encoded: BindingNode[] = []
  for (const [panel, binding] of Object.entries(value ?? {}).sort(([a], [b]) =>
    a < b ? -1 : a > b ? 1 : 0,
  )) {
    encoded.push({
      panel,
      text: binding.text,
      token: binding.token,
      variables: variables(binding.variables),
      visible: binding.visible,
      classes: classes(binding.class),
      style: wireStyle(binding.style),
      image: binding.src,
      press: binding.onPress !== undefined,
    })

    // Keep the press's handler under its panel.
    if (binding.onPress) {
      const handlers = layout.handle(node)
      const bound = handlers.bound ?? new Map()
      bound.set(panel, { handler: binding.onPress })
      handlers.bound = bound
    }
  }
  return encoded
}

/** send asks the host to apply change to the player in slot. */
function send(slot: number, change: Change): boolean {
  return call('Ui', UiRequest.toBinary({ player: slot, change })) !== undefined
}

/**
 * speakingName is the name the player's game knows a speaker by: their
 * name in its top bar, which is their connection's. A speaker with no name
 * yet gets one nobody holds, so the element stays hidden.
 */
function speakingName(player: Player): string {
  return connection(player)?.name || `#${player.slot}`
}

/**
 * held returns a range's change handler: a move reaches onMove with every
 * handle's value, each other phase of a hold reaches onHold, and a release
 * also reaches onChange.
 */
function held(props: Props): ChangeHandler {
  return (player: Player, event: RangeEvent) => {
    if (event.phase === 'moved') {
      props.onMove?.(player, event.values)
      return
    }
    if (event.phase) props.onHold?.(player, event.handle, event.phase)
    if (event.phase === 'released') props.onChange?.(player, event.values)
  }
}
