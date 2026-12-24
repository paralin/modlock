# The mod wasm_world_test runs to check the Entity class. Each chat command
# takes one step in the life of a model, a text, a particle, a unit, a pickup
# and an entity, through the methods they share, and logs what every call
# returned. main.luau takes the same steps.
from collections.abc import Callable

import modlock
from modlock import Angles, Entity, Player, Vector

# placed holds one entity of each kind, in the order make places them.
placed: list[Entity] = []


def report(name: str, *results: bool) -> None:
    """report logs a step's name and what its calls returned."""
    modlock.log(" ".join([name, *(str(result).lower() for result in results)]))


def step(name: str, run: Callable[[Entity, Player], bool]) -> None:
    """step registers a command that makes one call on every entity."""

    @modlock.command(name)
    def take(player: Player, args: str) -> None:
        report(name, *(run(entity, player) for entity in placed))


@modlock.command("make")
def make(player: Player, args: str) -> None:
    # Place one of each kind.
    model = modlock.create_model(
        modlock.ModelOptions(resource="models/crate.vmdl", position=Vector(1, 2, 3), facing=Angles(yaw=90))
    )
    text = modlock.create_text(modlock.TextOptions(text="one", position=Vector(4, 5, 6)))
    particle = modlock.create_particle(
        modlock.ParticleOptions(resource="particles/glow.vpcf", position=Vector(7, 8, 9))
    )
    unit = modlock.spawn_npc(
        modlock.NpcOptions(class_name="npc_trooper", unit="trooper_melee", team=4, position=Vector(10, 11, 12))
    )
    pickup = modlock.create_pickup("urn", Vector(13, 14, 15))
    entity = modlock.create_entity(modlock.EntityOptions(designer_name="prop_dynamic", position=Vector(16, 17, 18)))

    # Every one is an Entity, so one list holds them.
    if model and text and particle and unit and pickup and entity:
        placed.extend([model, text, particle, unit, pickup, entity])
        report("make", model.id == model.entity, pickup.present())


step("move", lambda entity, player: entity.move(Vector(100, 200, 300), Angles(yaw=30), Vector(x=5)))
step("turn", lambda entity, player: entity.move(facing=Angles(yaw=60)))
step("hide", lambda entity, player: entity.set_hidden(player, True))
step("reveal", lambda entity, player: entity.set_hidden(player, False))
step("only", lambda entity, player: entity.show_only_to([player.slot]))
step("all", lambda entity, player: entity.show_to_all())
step("remove", lambda entity, player: entity.remove())


@modlock.command("rename")
def rename(player: Player, args: str) -> None:
    text = placed[1]
    report("rename", isinstance(text, modlock.WorldObject) and text.set_text("two"))


@modlock.command("gone")
def gone(player: Player, args: str) -> None:
    """gone tries what is left of an entity that was removed."""
    pickup = placed[4]
    report("gone", placed[0].move(Vector()), isinstance(pickup, modlock.Pickup) and pickup.present())
