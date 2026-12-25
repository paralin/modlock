// Item quality checks setAbility's enhanced and corrupted, and
// keepItemQuality. When the server starts the mod with the argument probe, the
// mod adds a bot, enhances and corrupts items it holds, makes them standard
// again, and builds them into bigger ones with and without keeping their
// quality. Each change should leave the item, the bot's souls and the item's
// other upgrades as they were. The mod quits the server with PASS or FAIL.
import {
  addBot,
  log,
  modifiers,
  onFrame,
  onStart,
  serverCommand,
  type Ability,
  type Player,
} from 'modlock'

/**
 * lightning has an enhanced and a corrupted version and builds into capacitor,
 * which has both too.
 */
const lightning = 'upgrade_chain_lightning'
const capacitor = 'upgrade_capacitor'

/** health has no corrupted version and builds into fortitude, which has both. */
const health = 'upgrade_health'
const fortitude = 'upgrade_chonky'

/** penalty is the modifier the game puts on the owner of a corrupted item. */
const penalty = 'modifier_corrupted_penalty'

/** souls is enough to buy every item the check needs. */
const souls = 60_000

/** timeout is how many seconds the whole check may take before it fails. */
const timeout = 60

/** Steps is the check under way; each yield waits for the next frame. */
type Steps = Generator<undefined, void, undefined>

let steps: Steps | undefined
let now = 0
let deadline = 0

onStart((args) => {
  if (args.includes('probe')) {
    steps = check()
  }
})

onFrame((frame) => {
  // Do nothing unless the probe runs.
  now = frame.timeSeconds
  if (steps === undefined) {
    return
  }

  // Run the check until it ends, fails or takes too long.
  deadline ||= now + timeout
  try {
    if (now > deadline) {
      throw new Error('timed out')
    }
    if (steps.next().done) {
      finish()
    }
  } catch (error) {
    finish(String(error))
  }
})

/** check runs the whole check on one bot. */
function* check(): Steps {
  // Seat a bot that can shop anywhere, and wait for its hero to stand.
  serverCommand('citadel_allow_purchasing_anywhere 1')
  const bot = addBot({ name: 'Quality', team: 2, hero: 'hero_wraith' })
  if (bot === undefined) {
    throw new Error('the bot could not join')
  }
  while ((bot.pawn()?.health ?? 0) <= 0) {
    yield
  }
  yield* wait(2)

  // Run each part on a new hero.
  yield* changeQuality(bot)
  yield* refuse(bot)
  yield* build(bot)
}

/** changeQuality sets every quality on a held item and reads each back. */
function* changeQuality(bot: Player): Steps {
  // Hold a standard item.
  yield* start(bot, [lightning])
  const standard = held(bot, lightning)
  expect(!standard.enhanced && !standard.corrupted, 'a new item is standard')
  const purse = bot.pawn()?.souls

  // Give it each quality in turn, then both, then neither.
  for (const [enhanced, corrupted] of [
    [true, false],
    [false, true],
    [true, true],
    [false, false],
  ]) {
    const label = `enhanced ${enhanced}, corrupted ${corrupted}`
    expect(
      bot.setAbility({ ability: lightning, enhanced, corrupted }),
      `set ${label}`,
    )
    const item = held(bot, lightning)
    expect(
      item.enhanced === enhanced && item.corrupted === corrupted,
      `read ${label}`,
    )

    // The game adds the penalty at once and removes it within about a second.
    // The item stays the same one.
    yield* wait(1.5)
    const penalized = modifiers(bot.pawn()?.entity ?? 0).some(
      (modifier) =>
        modifier.name === penalty && modifier.ability === item.entity,
    )
    expect(penalized === corrupted, `penalty with ${label}`)
    expect(item.entity === standard.entity, `same item with ${label}`)
    expect(bot.pawn()?.souls === purse, `same souls with ${label}`)
    log(`${label}: upgrades ${item.upgrades}`)
  }
  expect(
    held(bot, lightning).state === standard.state,
    'the standard item is as it began',
  )

  // An option left out keeps what the item has.
  bot.setAbility({ ability: lightning, corrupted: true })
  bot.setAbility({ ability: lightning, enhanced: true })
  const both = held(bot, lightning)
  expect(both.enhanced && both.corrupted, 'enhancing keeps the corruption')
}

/** refuse asks for qualities the game does not have. */
function* refuse(bot: Player): Steps {
  // The game has no corrupted version of this item.
  yield* start(bot, [health])
  expect(
    !bot.setAbility({ ability: health, corrupted: true }),
    `refuse a corrupted ${health}`,
  )
  expect(!held(bot, health).corrupted, `${health} stays as it was`)

  // A hero's own ability keeps its tiers in the same bits.
  const ability = bot.abilities().find((item) => item.slot === 0)
  expect(
    ability !== undefined &&
      !bot.setAbility({ ability: ability.name, enhanced: true }),
    'refuse to enhance an ability',
  )
}

/** build buys bigger items from components that have a quality. */
function* build(bot: Player): Steps {
  // Hold components that are not standard, and keep their quality.
  yield* start(bot, [lightning, health])
  expect(bot.keepItemQuality(), 'keep the quality')
  bot.setAbility({ ability: lightning, enhanced: true, corrupted: true })
  bot.setAbility({ ability: health, enhanced: true })

  // The bigger items take it.
  buy(bot, capacitor)
  buy(bot, fortitude)
  const first = held(bot, capacitor)
  const second = held(bot, fortitude)
  expect(first.enhanced && first.corrupted, `${capacitor} keeps both`)
  expect(second.enhanced && !second.corrupted, `${fortitude} stays enhanced`)
  expect(!has(bot, lightning) && !has(bot, health), 'the components are used')

  // A standard component gives nothing, though the hero holds better items.
  yield* start(bot, [lightning, health])
  bot.setAbility({ ability: lightning, enhanced: true })
  buy(bot, fortitude)
  expect(!held(bot, fortitude).enhanced, `${fortitude} stays standard`)

  // Without keeping it, the bigger item is the game's own.
  expect(bot.keepItemQuality(false), 'stop keeping the quality')
  buy(bot, capacitor)
  expect(!held(bot, capacitor).enhanced, `${capacitor} is standard`)
}

/** start gives the bot a new hero that holds items. */
function* start(bot: Player, items: readonly string[]): Steps {
  bot.resetHero(souls)
  yield* wait(1)
  for (const item of items) {
    expect(bot.giveItem(item), `give ${item}`)
  }
  yield* wait(0.5)
}

/** buy has the shop sell the bot an item. */
function buy(bot: Player, item: string): void {
  expect(bot.buyItem(item), `buy ${item}`)
}

/** has reports whether the bot holds an item. */
function has(bot: Player, item: string): boolean {
  return bot.abilities().some((ability) => ability.name === item)
}

/** held returns an item the bot holds. */
function held(bot: Player, item: string): Ability {
  const found = bot.abilities().find((ability) => ability.name === item)
  if (found === undefined) {
    throw new Error(`the bot does not hold ${item}`)
  }
  return found
}

/** wait lets seconds pass. */
function* wait(seconds: number): Steps {
  const until = now + seconds
  while (now < until) {
    yield
  }
}

/** expect fails the check unless ok, naming what it looked at. */
function expect(ok: boolean, what: string): void {
  if (!ok) {
    throw new Error(what)
  }
}

/** finish logs the verdict and quits the server. */
function finish(problem?: string): void {
  steps = undefined
  log(
    problem === undefined
      ? 'Item quality probe PASS'
      : `Item quality probe FAIL: ${problem}`,
  )
  serverCommand('quit')
}
