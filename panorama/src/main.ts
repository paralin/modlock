// The Modlock renderer draws the interfaces mods show the local player. Its
// layout holds the relay panel; this script draws each mod's tree with stock
// panels over the game's HUD, which stays on screen in every match, and its
// stock guard hides the parts of that HUD the trees' roots list while the
// screen is live, freeing the cursor while one asks. A press runs the console
// command that sends it to the server.

import { GameAction } from '../../src/wasm/ui/ui.pb.js'
import { ClassAction, gameActionCommand, GameActions } from './wire/actions.js'
import { Bridge } from './wire/bridge.js'
import { AddonLayouts, pressCommand } from './draw.js'
import { StockGuard } from './guard.js'
import { gameHud, mountInterfaceLayer } from './mount.js'
import { Cursor, readScreenHud } from './hud.js'
import { Interfaces } from './interfaces.js'
import { LeaveButton } from './leave.js'
import type { MenuHost } from './draw/menu.js'
import { OverlayReader, stockOf } from './overlay.js'

/**
 * defaultBridge is the relay page a package without the session's boot script
 * reads, which serves the screen on the default port.
 */
const defaultBridge = 'https://hyperline.gg/app/relay/bridge.html'

const context = $.GetContextPanel()
const game = gameHud(context)
const root = mountInterfaceLayer(
  (type, parent, id) => $.CreatePanel(type, parent, id),
  context,
  'ModlockUi',
)
// The drawing reaches the game through $, and plays sounds through the game's
// global sound call. Presses and edits go to the host as console commands, and
// each mod's layouts load from the content addon its tree names.
const layouts = new AddonLayouts()
const cursor = new Cursor((event, ...values) => {
  $.DispatchEvent(event, ...values)
}, game)
// menuHost tells the menus and the game actions when a stock overlay has the
// player's input, and following mods hear which one it is.
const overlays = new OverlayReader(game)
const menuHost: MenuHost = {
  allowed: () => stock.allowed(),
  stock: () => stockOf(overlays.read()),
  capture: (open) => cursor.menuCapture(open),
  resume: () => {
    $.DispatchEvent('CitadelResumePlaying', game)
  },
}

/** run sends one console command; a refused name leaves an empty one unsent. */
function run(line: string): void {
  if (line) $.DispatchEvent('CitadelConCommand', line)
}

const actions = new GameActions(
  (mod, action, phase) => run(gameActionCommand(mod, action, phase)),
  menuHost,
  (seconds, callback) => {
    $.Schedule(seconds, callback)
  },
)
// The game marks its context action panel with gDetailView while Extra Info
// is held. The panel is found again once the game replaces it.
let detailPanel: Panel | null = null
const extraInfo = new ClassAction(
  GameAction.EXTRA_INFO,
  () => {
    if (!detailPanel?.IsValid())
      detailPanel = game.FindChildTraverse('context_action_container')
    return detailPanel?.BHasClass('gDetailView') ?? false
  },
  actions,
  (seconds, callback) => {
    $.Schedule(seconds, callback)
  },
)
const interfaces = new Interfaces({
  panorama: {
    CreatePanel: (...args: Parameters<typeof $.CreatePanel>) =>
      $.CreatePanel(...args),
    DispatchEvent: (event: string, ...values: unknown[]) =>
      $.DispatchEvent(event, ...values),
    Msg: (...values: unknown[]) => $.Msg(...values),
    MousePosition: () => $.MousePosition(),
    RegisterEventHandler: (event, panel, handler) =>
      $.RegisterEventHandler(event, panel as Panel, handler),
    PlaySound: (sound: string) => PlayUISoundEvent(sound),
    StopSound: (playing: number) => {
      StopUISoundEvent(playing)
    },
    Schedule: (seconds: number, callback: () => void) => {
      $.Schedule(seconds, callback)
    },
    Localize: (token: string, panel: object) => $.Localize(token, panel),
    Language: () => (typeof $.Language === 'function' ? $.Language() : ''),
  },
  layer: root,
  command: run,
  overlay: () => overlays.read(),
  layouts,
  menuHost,
})
const stock = new StockGuard(
  game,
  {
    Schedule: (seconds, callback) => {
      $.Schedule(seconds, callback)
    },
    now: () => Date.now() / 1000,
    listen: (panel, handler) => {
      $.RegisterEventHandler('Activated', panel as Panel, () => {
        handler()
      })
    },
    press: (mod, node) => run(pressCommand(mod, node)),
    create: (type, parent, id, properties = {}) =>
      $.CreatePanel(type, parent as Panel, id, properties),
    localize: (token, panel) => $.Localize(token, panel),
    dispatch: (event, ...values) => {
      $.DispatchEvent(event, ...values)
    },
  },
  // Hiding the whole HUD leaves this layout, which reads the screens.
  [context],
)
// While a screen is live, the escape menu's Leave asks the server to release
// the player, so the server can undo what it set on them first.
const leave = new LeaveButton(game, {
  create: (type, parent, id, properties) =>
    $.CreatePanel(type, parent as unknown as Panel, id, properties),
  command: run,
  disconnect: () => {
    $.DispatchEvent('CitadelDisconnectFromGame')
  },
  Schedule: (seconds, callback) => {
    $.Schedule(seconds, callback)
  },
})
leave.release()
// The game says the player is leaving as they ask to, and as it shuts the
// map down; a server that just goes away says neither, and the guard's lease
// runs out instead. Both events go on to other handlers, and close the
// tooltips and windows the mods' panels opened and the sounds they started.
for (const event of ['CitadelDisconnectFromGame', 'GameSystemGameShutdown']) {
  $.RegisterForUnhandledEvent(event, () => {
    // End every press and give back what the screen held.
    stock.leave()
    leave.release()
    actions.cancel()
    interfaces.release()
    cursor.set(false, 0)
    return false
  })
}
$.RegisterForUnhandledEvent('CitadelScoreboardToggle', (pressed: boolean) => {
  interfaces.scoreboard(pressed)
  actions.change(GameAction.SCOREBOARD, pressed)
  return false
})
new Bridge(
  context.FindChildTraverse('ModlockUiState')!,
  // The session's boot script names the page for its relay and port.
  context.GetAttributeString('modlock_bridge', defaultBridge),
  (screen) => {
    // Read every root's HUD, cursor, and action settings once per screen.
    const hud = readScreenHud(screen)
    actions.follow(hud.gameActionMods)
    extraInfo.follow(hud.gameActionMods)

    // Each other part of the renderer follows what the new screen asks of it.
    layouts.follow(screen)
    stock.screen(
      screen ? hud.hiddenParts : null,
      hud.abilityBarMods,
      hud.abilityRows,
      hud.tweaks,
    )
    cursor.set(hud.cursorFreed, hud.cursorAsks)
    if (screen && stock.allowed()) leave.hold()
    else leave.release()
    interfaces.draw(screen)
  },
  () => stock.alive(),
)
