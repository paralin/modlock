// The mod wasm_world_test runs to check that a published mod keeps working.
// build/mod.js is this source as the library built it before WorldObject, Npc
// and Pickup shared the Entity class, so it calls the host methods that are now
// deprecated. Never build it again: a newer library calls newer methods, and
// may not compile it. Each chat command takes one step in the life of a model,
// a text, a particle, a unit, a pickup and an entity, and logs what every call
// returned.
import {
  command,
  createEntity,
  createModel,
  createParticle,
  createPickup,
  createText,
  log,
  moveEntity,
  type Npc,
  type Pickup,
  type Player,
  removeEntity,
  showEntityOnlyTo,
  showEntityToAll,
  spawnNpc,
  type WorldObject,
} from 'modlock'

let model: WorldObject | undefined
let text: WorldObject | undefined
let particle: WorldObject | undefined
let unit: Npc | undefined
let pickup: Pickup | undefined
let entity = 0

/** step registers a command and logs its results after its name. */
function step(name: string, run: (player: Player) => unknown[]): void {
  command(name, (player) => {
    log(name, ...run(player).map(String))
  })
}

step('make', () => {
  // Place one of each kind.
  model = createModel({
    resource: 'models/crate.vmdl',
    position: { x: 1, y: 2, z: 3 },
    facing: { pitch: 0, yaw: 90, roll: 0 },
  })
  text = createText({ text: 'one', position: { x: 4, y: 5, z: 6 } })
  particle = createParticle({
    resource: 'particles/glow.vpcf',
    position: { x: 7, y: 8, z: 9 },
  })
  unit = spawnNpc({
    className: 'npc_trooper',
    unit: 'trooper_melee',
    team: 4,
    position: { x: 10, y: 11, z: 12 },
  })
  pickup = createPickup('urn', { x: 13, y: 14, z: 15 })
  entity =
    createEntity({
      designerName: 'prop_dynamic',
      subclass: '',
      team: 0,
      position: { x: 16, y: 17, z: 18 },
    }) ?? 0

  // Say which were made, and which objects have an entity.
  return [
    ...[model, text, particle, unit, pickup].map((made) => made !== undefined),
    entity !== 0,
    model?.entity() !== undefined,
    text?.entity() !== undefined,
    particle?.entity() !== undefined,
    pickup?.present(),
  ]
})

step('move', () => {
  const at = { x: 100, y: 200, z: 300 }
  return [
    model?.move(at),
    text?.move(at),
    particle?.move(at, { pitch: 0, yaw: 45, roll: 0 }),
    unit?.move(at, { pitch: 0, yaw: 30, roll: 0 }, { x: 5, y: 0, z: 0 }),
    moveEntity(pickup?.entity ?? 0, at),
    moveEntity(entity, undefined, { pitch: 0, yaw: 60, roll: 0 }),
  ]
})

step('rename', () => [text?.setText('two')])

step('hide', (player) => [
  model?.setHidden(player, true),
  text?.setHidden(player, true),
  particle?.setHidden(player, true),
])

step('reveal', (player) => [
  model?.setHidden(player, false),
  text?.setHidden(player, false),
  particle?.setHidden(player, false),
])

step('only', (player) => [
  model?.showOnlyTo([player.slot]),
  text?.showOnlyTo([player.slot]),
  particle?.showOnlyTo([player.slot]),
  showEntityOnlyTo(unit?.entity ?? 0, [player.slot]),
  showEntityOnlyTo(pickup?.entity ?? 0, [player.slot]),
  showEntityOnlyTo(entity, [player.slot]),
])

step('all', () => [
  model?.showToAll(),
  text?.showToAll(),
  particle?.showToAll(),
  showEntityToAll(unit?.entity ?? 0),
  showEntityToAll(pickup?.entity ?? 0),
  showEntityToAll(entity),
])

step('remove', () => [
  model?.remove(),
  text?.remove(),
  particle?.remove(),
  unit?.remove(),
  pickup?.remove(),
  removeEntity(entity),
  model?.move({ x: 0, y: 0, z: 0 }),
  pickup?.present(),
])
