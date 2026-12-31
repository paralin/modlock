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
// hideHud hides parts of the game's own HUD from a player, such as their health
// bar or the notice for each boon, until the mod lists them no more, hides the
// player's interface, or stops. hideHudForAll hides parts from every player,
// those who join later included, on top of each player's own. Modlock gives
// them back on its own when the player leaves, by the menu, to the hideout or
// with a server that goes away, so a mod has nothing to clean up.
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

import {
  type Timeline as WireTimeline,
  TimelineClock,
} from '../../src/wasm/ui/ui.pb.js'
import { expireChat, forgetChat, hearChat } from './chat.js'
import {
  type ChatEvent,
  type GameAction,
  type Player,
  type RangeEvent,
  readField,
  type UiActionEvent,
  type UiDocumentEvent,
  type UiOverlayEvent,
  type UiPlacementEvent,
  type UiWindowEvent,
  type Wheel,
} from './host.gen.js'
import { players } from './players.js'
import { forgetSpeakers, speakersChanged } from './speakers.js'
import type { Child, Component, Props, UiElement } from './ui/element-types.js'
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
  Timeline,
  TopBarRow,
} from './ui/screen-types.js'
import { fragment } from './ui/place.js'
import {
  draw,
  drawAll,
  drawWindow,
  dropScreen,
  handlersOf,
  redraw,
  resetScreen,
} from './ui/screen.js'
import { everyone, view, views } from './ui/view.js'
import { dropWindows } from './ui/window.js'
import {
  classes,
  useDenseUiRecords as setDenseUiRecords,
  wireStyle,
} from './ui/wire.js'

export * from './ui/element-types.js'
export * from './ui/screen-types.js'
export * from './ui/style-types.js'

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
  return redraw(player, { ...view(player), root }, ['view'])
}

/**
 * hideHud hides parts of the game's own HUD from player until the next call;
 * an empty list shows them all again.
 */
export function hideHud(player: Player, parts: readonly HudPart[]): boolean {
  return redraw(player, { ...view(player), hud: parts }, [])
}

/**
 * hideHudForAll hides parts of the game's own HUD from every player, now and
 * as each joins, until the next call; an empty list shows them all again. A
 * player's own hideHud list adds to it.
 */
export function hideHudForAll(parts: readonly HudPart[]): void {
  everyone.hud = parts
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
  return redraw(
    player,
    {
      ...current,
      cursor: free,
      asks: free ? current.asks + 1 : current.asks,
    },
    [],
  )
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
  return redraw(
    player,
    {
      ...view(player),
      bar: onPress ? { handler: onPress } : undefined,
    },
    [],
  )
}

/**
 * followAction calls onPhase with each phase of action, a game action such as
 * 'scoreboard' or 'extraInfo', each time player uses it, on whichever key they
 * bound it to: 'pressed' once, then 'released' or 'cancelled' once. The game
 * still does what the action does. A press made while a stock overlay, such as
 * chat, the shop or the escape menu, has the player's input reports nothing,
 * and one held as such an overlay opens is cancelled. Without onPhase the mod
 * stops following. Actions reach the mod only while its screen holds the
 * player's HUD.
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
  return redraw(player, { ...current, actions }, [])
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
  return redraw(
    player,
    {
      ...current,
      overlay: onChange && { handler: onChange },
    },
    [],
  )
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
  return redraw(
    player,
    {
      ...current,
      placement: onPlace && { handler: onPlace },
    },
    [],
  )
}

/**
 * inHudFrame draws player's interface inside the HUD's frame instead of the
 * whole screen. The frame is the screen itself, except on a screen wider
 * than 16:9 where the player keeps the HUD in its middle 16:9, so an
 * interface aligned to the frame's edges lines up with the game's HUD.
 */
export function inHudFrame(player: Player, on: boolean): boolean {
  const current = view(player)
  return redraw(player, { ...current, hudFrame: on }, [])
}

/**
 * overShop keeps player's interface visible and clickable while the player
 * has the stock shop open, in a client that otherwise hides interfaces under
 * it. It covers the whole interface, so show only what belongs beside the
 * shop while followOverlay reports 'shop'. The escape menu and popups still
 * hide it.
 */
export function overShop(player: Player, on: boolean): boolean {
  const current = view(player)
  return redraw(player, { ...current, overShop: on }, [])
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
  return redraw(viewer, { ...view(viewer), display: rows.slice(0, 64) }, [])
}

/**
 * minimapMarkers places custom markers on viewer's minimap at world
 * coordinates. Updating a marker with the same id moves or recolors it in
 * place; calling with an empty list removes all markers. Optional bounds
 * override the map's world bounds for projection.
 */
export function minimapMarkers(
  viewer: Player,
  markers: readonly MinimapMarker[] = [],
  bounds?: MinimapBounds,
): boolean {
  return redraw(
    viewer,
    {
      ...view(viewer),
      minimapMarkers: markers.slice(0, 64),
      minimapBounds: bounds,
    },
    [],
  )
}

/**
 * topBarDisplay customizes players' portraits and corner badges on viewer's
 * top bar. Calling with an empty list restores the game's own portraits and
 * removes badges.
 */
export function topBarDisplay(
  viewer: Player,
  rows: readonly TopBarRow[] = [],
): boolean {
  return redraw(
    viewer,
    { ...view(viewer), topBarDisplay: rows.slice(0, 64) },
    [],
  )
}

/**
 * unsecuredSouls sets the unsecured-souls readout under viewer's souls. Pass
 * 0 to hide the readout, or undefined to restore the game's own readout.
 */
export function unsecuredSouls(viewer: Player, amount?: number): boolean {
  return redraw(viewer, { ...view(viewer), unsecuredSouls: amount }, [])
}

/**
 * itemDisplay swaps base items' icons, names and descriptions in HUD item
 * slots, active slots, Tab scoreboard and item tooltips for viewer. Calling
 * with an empty list restores the stock item presentation.
 */
export function itemDisplay(
  viewer: Player,
  items: readonly ItemDisplayOverride[] = [],
): boolean {
  return redraw(
    viewer,
    { ...view(viewer), itemDisplay: items.slice(0, 32) },
    [],
  )
}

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
  if (everyone.sheets.includes(path)) {
    return true
  }

  // Redraw every interface with the new sheet.
  everyone.sheets.push(path)
  for (const current of views.values()) {
    draw(current.player, [])
  }
  return true
}

/** sheetPart matches one segment of a sheet's path. */
const sheetPart = /^[\w.-]+$/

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
  return redraw(player, { ...view(player), routes }, ['routes'])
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
  if (overlay || placement) {
    views.set(player.slot, { ...view(player), overlay, placement })
  }

  // Reset the screen, then redraw a root that still has something to carry.
  if (!resetScreen(player)) return false
  return (everyone.hud.length === 0 && !overlay && !placement) || draw(player)
}

/**
 * joined draws what the mod shows every player for a player who joined,
 * such as hideHudForAll's parts.
 */
export function joined(player: Player): void {
  if (everyone.hud.length !== 0) draw(player)
}

/**
 * away forgets the screen of a player whose client disconnected, since the
 * client lost it; returned sends it whole again when they come back. What
 * the mod shows them, such as their notices, stays.
 */
export function away(player: Player): void {
  dropScreen(player.slot)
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
  dropScreen(player.slot)
  dropWindows(player.slot)
  forgetSpeakers(player.slot)
  if (forgetChat(player.slot)) drawAll(['chat'])
}

/**
 * heard shows a chat line to every player who may read it, if the mod shows
 * chat lines.
 */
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
  return redraw(
    player,
    {
      ...current,
      notices: [...current.notices, notice].slice(-maxNotices),
    },
    ['notices'],
  )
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
  return redraw(
    player,
    {
      ...current,
      cues: [...current.cues, cue].slice(-maxCues),
    },
    [],
  )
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
  return redraw(
    player,
    {
      ...current,
      timelines: new Map(current.timelines).set(id, wire),
    },
    [],
  )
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
  return redraw(player, { ...current, timelines }, [])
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
  // A click on the game's ability bar names its slot, which no node's id does.
  const bar = abilityBarNode.exec(node)
  if (bar && action === '') {
    views.get(player.slot)?.bar?.handler(player, Number(bar[1]))
    return
  }

  // A press with an action came from a layout's bound panel or its script,
  // not a button.
  const handlers = handlersOf(player.slot, node)
  if (action === '') {
    handlers?.press?.handler(player)
    return
  }
  const bound = handlers?.bound?.get(action)
  if (bound) bound.handler(player)
  else handlers?.action?.handler(player, action, parsed(payload))
}

/** abilityBarNode matches the node of a click on the game's ability bar. */
const abilityBarNode = /^ability:([0-3])$/

/** parsed reads a payload's JSON, or undefined for none and for text it cannot read. */
function parsed(payload: string): unknown {
  if (payload === '') return undefined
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
  const handlers = handlersOf(player.slot, node)
  if (typeof value === 'object' && value !== null && 'delta' in value) {
    handlers?.wheel?.handler(player, value)
  } else {
    handlers?.change?.handler(player, value)
  }
}

/**
 * submitted runs the handler of the document input whose submission ended,
 * with the whole document or why it failed.
 */
export function submitted(event: UiDocumentEvent): void {
  const { player, node, result } = event
  const document = handlersOf(player.slot, node)?.document
  if (!document || !result) return
  if ('text' in result) document.submit(player, result.text)
  else document.fail?.(player, result.reason)
}

/** windowed draws the rows of a list that a player's screen asks for. */
export function windowed(event: UiWindowEvent): void {
  const { player, node, first, count, focus } = event
  drawWindow(player, node, { first, count, focus })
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

/** now is the game clock at the last frame, in seconds. */
let now = 0

/** nextNotice numbers the next notice, which keys it in the stack. */
let nextNotice = 0

/** maxNotices bounds the stack; a newer notice pushes out the oldest. */
const maxNotices = 4

/** nextCue numbers the next sound, so the renderer plays each once. */
let nextCue = 1

/** nextRun numbers the next timeline run, so each play is a new run. */
let nextRun = 1

/**
 * maxCues is how many sounds the root keeps, so a player whose screens come
 * slower than the mod plays sounds misses none of the last few.
 */
const maxCues = 8
