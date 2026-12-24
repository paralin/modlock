#include "modlock/gameinterop/pawn_functions.h"

#include "modlock/gameinterop/entity_abi.h"

namespace modlock::gameinterop {

std::expected<TeleportClientCamera, std::string> ResolveTeleportClientCamera(
    const ModuleImage& server) {
  // The first receiver is unused. The helper teleports its second argument,
  // then sends user message 321 with all three camera axes to that pawn's client.
  auto address = ResolveSignature(server, "pawn.teleport-client-camera");
  if (!address) {
    return std::unexpected(address.error());
  }
  return reinterpret_cast<TeleportClientCamera>(*address);
}

std::expected<WarpOntoZipline, std::string> ResolveWarpOntoZipline(const ModuleImage& server) {
  auto address = ResolveSignature(server, "ability.warp-onto-zipline");
  if (!address) {
    return std::unexpected(address.error());
  }
  return reinterpret_cast<WarpOntoZipline>(*address);
}

std::expected<PawnMotion, std::string> ResolvePawnMotion(const ModuleImage& server) {
  // Resolve the three setters, or fail at the first missing one.
  PawnMotion motion{};
  const SignatureCall signatures[] = {
      {"entity.set-abs-origin", &motion.set_origin},
      {"entity.set-abs-angles", &motion.set_angles},
      {"entity.set-abs-velocity", &motion.set_velocity},
  };
  auto resolved = ResolveSignatures(server, signatures);
  if (!resolved) {
    return std::unexpected(resolved.error());
  }
  return motion;
}

std::expected<ItemFunctions, std::string> ItemFunctions::Resolve(const ModuleImage& server) {
  // Resolve the item add, remove and slot swap functions.
  ItemFunctions functions{};
  const SignatureCall signatures[] = {
      {"pawn.add-item", &functions.add},
      {"ability.remove-item", &functions.remove},
      {"ability.swap-item-slots", &functions.swap_slots},
  };
  auto resolved = ResolveSignatures(server, signatures);
  if (!resolved) {
    return std::unexpected(resolved.error());
  }

  // Resolve the upgrade bits setter.
  auto bits = ResolveSetUpgradeBits(server);
  if (!bits) {
    return std::unexpected(bits.error());
  }
  functions.set_bits = *bits;
  return functions;
}

std::expected<ImbueFunctions, std::string> ImbueFunctions::Resolve(const ModuleImage& server,
                                                                   void* schema) {
  ImbueFunctions functions{};
  const auto effects =
      SchemaFieldOf(schema, "server.dll", "CitadelAbilityVData", "m_TargetAbilityEffectsToApply");
  if (!effects) {
    return std::unexpected(effects.error());
  }
  functions.effects = static_cast<uint32_t>(effects->offset);
  const SignatureCall signatures[] = {
      {"ability.accepts-imbue", &functions.accepts},
      {"item.imbue", &functions.imbue},
  };
  auto resolved = ResolveSignatures(server, signatures);
  if (!resolved) {
    return std::unexpected(resolved.error());
  }
  return functions;
}

std::expected<TrainFunctions, std::string> TrainFunctions::Resolve(const ModuleImage& server) {
  TrainFunctions functions{};
  const SignatureCall signatures[] = {
      {"pawn.train-or-upgrade-ability", &functions.train_or_upgrade},
  };
  auto resolved = ResolveSignatures(server, signatures);
  if (!resolved) {
    return std::unexpected(resolved.error());
  }
  return functions;
}

std::expected<BuyFunctions, std::string> BuyFunctions::Resolve(const ModuleImage& server) {
  BuyFunctions functions{};
  const SignatureCall signatures[] = {
      {"pawn.buy-item", &functions.buy},
  };
  auto resolved = ResolveSignatures(server, signatures);
  if (!resolved) {
    return std::unexpected(resolved.error());
  }
  return functions;
}

}  // namespace modlock::gameinterop
