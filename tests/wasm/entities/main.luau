--!strict
-- The mod wasm_world_test runs to check the Entity class. Each chat command
-- takes one step in the life of a model, a text, a particle, a unit, a pickup
-- and an entity, through the methods they share, and logs what every call
-- returned. main.py takes the same steps.
local modlock = require("@modlock")

type Entity = modlock.Entity

-- placed holds one entity of each kind, in the order make places them.
local placed: { Entity } = {}
local text: modlock.WorldObject? = nil
local pickup: modlock.Pickup? = nil

-- report logs a step's name and what its calls returned.
local function report(name: string, results: { boolean })
	local words = { name }
	for _, result in results do
		table.insert(words, tostring(result))
	end
	modlock.log(table.concat(words, " "))
end

-- step registers a command that makes one call on every entity.
local function step(name: string, run: (entity: Entity, player: modlock.Player) -> boolean)
	modlock.command(name, function(player)
		local results = {}
		for _, entity in placed do
			table.insert(results, run(entity, player))
		end
		report(name, results)
	end)
end

modlock.command("make", function()
	-- Place one of each kind.
	local model = modlock.createModel({
		resource = "models/crate.vmdl",
		position = { x = 1, y = 2, z = 3 },
		facing = { pitch = 0, yaw = 90, roll = 0 },
	})
	text = modlock.createText({ text = "one", position = { x = 4, y = 5, z = 6 } })
	local particle = modlock.createParticle({
		resource = "particles/glow.vpcf",
		position = { x = 7, y = 8, z = 9 },
	})
	local unit = modlock.spawnNpc({
		className = "npc_trooper",
		unit = "trooper_melee",
		team = 4,
		position = { x = 10, y = 11, z = 12 },
	})
	pickup = modlock.createPickup("urn", { x = 13, y = 14, z = 15 })
	local entity = modlock.createEntity({
		designerName = "prop_dynamic",
		subclass = "",
		team = 0,
		position = { x = 16, y = 17, z = 18 },
	})

	-- Every one is an Entity, so one list holds them.
	if model and text and particle and unit and pickup and entity then
		placed = { model, text, particle, unit, pickup, entity }
		report("make", { model.id == model.entity, pickup:present() })
	end
end)

step("move", function(entity)
	return entity:move({ x = 100, y = 200, z = 300 }, { pitch = 0, yaw = 30, roll = 0 }, { x = 5, y = 0, z = 0 })
end)
step("turn", function(entity)
	return entity:move(nil, { pitch = 0, yaw = 60, roll = 0 })
end)
step("hide", function(entity, player)
	return entity:setHidden(player, true)
end)
step("reveal", function(entity, player)
	return entity:setHidden(player, false)
end)
step("only", function(entity, player)
	return entity:showOnlyTo({ player.slot })
end)
step("all", function(entity)
	return entity:showToAll()
end)
step("remove", function(entity)
	return entity:remove()
end)

modlock.command("rename", function()
	report("rename", { text ~= nil and text:setText("two") })
end)

-- gone tries what is left of an entity that was removed.
modlock.command("gone", function()
	report("gone", { placed[1]:move({ x = 0, y = 0, z = 0 }), pickup ~= nil and pickup:present() })
end)
