#include "modlock/gameinterop/entity_dynamics.h"

#include "modlock/gameinterop/game_symbols.h"
#include "try.h"

namespace modlock::gameinterop {

std::expected<EntityDynamics, std::string> EntityDynamics::Resolve(const ModuleImage& server) {
  EntityDynamics dynamics{};
  const SignatureCall signatures[] = {
      {"entity.abs-velocity", &dynamics.velocity},
      {"entity.apply-abs-velocity-impulse", &dynamics.push},
      {"entity.apply-local-angular-velocity-impulse", &dynamics.spin},
  };
  MODLOCK_CHECK(ResolveSignatures(server, signatures));
  return dynamics;
}

}  // namespace modlock::gameinterop
