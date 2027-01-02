//go:build deps_only

#include "wasm/ui/ui_locales.h"

namespace modlock::wasm {

bool HasModLocaleToken(const ui::Node& node, const LocaleCatalog& locales) {
  if (!node.token().empty() && locales.HasKey(node.token())) {
    return true;
  }
  if (node.tooltip().starts_with('#') && locales.HasKey(node.tooltip())) {
    return true;
  }
  for (const auto& binding : node.bindings()) {
    if (binding.has_token() && !binding.token().empty() && locales.HasKey(binding.token())) {
      return true;
    }
  }
  for (const auto& row : node.top_bar_display()) {
    if (row.has_badge() && row.badge().text().starts_with('#') &&
        locales.HasKey(row.badge().text())) {
      return true;
    }
    for (const auto& badge : row.badges()) {
      if (badge.text().starts_with('#') && locales.HasKey(badge.text())) {
        return true;
      }
    }
  }
  for (const auto& item : node.item_display()) {
    if ((item.name().starts_with('#') && locales.HasKey(item.name())) ||
        (item.description().starts_with('#') && locales.HasKey(item.description()))) {
      return true;
    }
  }
  return false;
}

void ResolveNodeLocales(ui::Node& node, const LocaleCatalog& locales, std::string_view language) {
  if (!node.token().empty() && locales.HasKey(node.token())) {
    node.set_text(locales.Resolve(language, node.token(), node.variables(), node.text()));
    node.clear_token();
  }
  if (node.tooltip().starts_with('#') && locales.HasKey(node.tooltip())) {
    node.set_tooltip(locales.Resolve(language, node.tooltip(), node.variables()));
  }
  for (auto& binding : *node.mutable_bindings()) {
    if (binding.has_token() && !binding.token().empty() && locales.HasKey(binding.token())) {
      const std::string_view fallback = binding.has_text() ? binding.text() : std::string_view{};
      binding.set_text(locales.Resolve(language, binding.token(), binding.variables(), fallback));
      binding.clear_token();
    }
  }
  for (auto& row : *node.mutable_top_bar_display()) {
    if (row.has_badge() && row.badge().text().starts_with('#') &&
        locales.HasKey(row.badge().text())) {
      row.mutable_badge()->set_text(
          locales.Resolve(language, row.badge().text(), node.variables()));
    }
    for (auto& badge : *row.mutable_badges()) {
      if (badge.text().starts_with('#') && locales.HasKey(badge.text())) {
        badge.set_text(locales.Resolve(language, badge.text(), node.variables()));
      }
    }
  }
  for (auto& item : *node.mutable_item_display()) {
    if (item.name().starts_with('#') && locales.HasKey(item.name())) {
      item.set_name(locales.Resolve(language, item.name(), node.variables()));
    }
    if (item.description().starts_with('#') && locales.HasKey(item.description())) {
      item.set_description(locales.Resolve(language, item.description(), node.variables()));
    }
  }
}

}  // namespace modlock::wasm
