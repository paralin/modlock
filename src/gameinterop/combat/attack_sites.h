#pragma once

#include <cstddef>
#include <cstdint>
#include <safetyhook.hpp>

#include "gameinterop/code_site.h"
#include "gameinterop/list_entry.h"

// Some attacks decide for themselves who is on the attacker's team, past the
// checks that free-for-all hooks for every attack. kPairSites has a row for each
// place that asks about two heroes, kTraceSites one for each trace that names
// the teams it visits, and kSearchSites one for each search that would find its
// own user. kQuerySites has a row for each shape of the search most abilities
// share. When a game update moves one, the log names what the match loses,
// and its signature and its row are all there is to mend.
//
// Only the Windows server has these places.
namespace modlock::gameinterop::attack_sites {

using Context = safetyhook::Context;
using Register = uintptr_t Context::*;

// Holds is what a register points at: a hero, an ability it owns, a modifier it
// cast, or the start of the path to a hero or modifier that no register holds.
enum class Holds { kHero, kAbility, kModifier, kEntry, kModifierEntry };

struct Operand {
  Register reg;
  Holds holds = Holds::kHero;
  // For kEntry. A signature covers the game's own read along the same path.
  EntryPath<Context> path = {};
};

// Answer is what PairThunk makes of the register that decides. The game reads
// that value for nothing but this decision.
enum class Answer {
  // For rivals. The low byte is one of two teams about to be compared: make
  // them differ.
  kDiffer,
  // For rivals. The register is a friend's yes, or whom the game is about to
  // ask about: clear it, because nobody is a friend of null.
  kClear,
  // For an attacker that found itself or its squad. The register is null unless
  // the game has a reason to spare the target: give it one.
  kSpare,
};

struct PairSite {
  CodeSite site;
  Operand attacker;
  Operand target;
  Register decides;
  Answer answer;
  const char* loss;
};

inline constexpr PairSite kPairSites[] = {
    // cmp [rsi+?], al
    {{"team.melee-compare", 0, "38 86"},
     {&Context::rdi},
     {&Context::rsi},
     &Context::rax,
     Answer::kDiffer,
     "melee does not hurt a rival"},
    // cmp bl, [rax+?]
    {{"team.uppercut-search", 0x10, "3A 98"},
     {&Context::rax},
     {&Context::rdi},
     &Context::rbx,
     Answer::kDiffer,
     "Bebop's uppercut leaves out rivals"},
    // cmp [rsi+?], al
    {{"team.uppercut-damage", 0xb0, "38 86"},
     {&Context::rbx},
     {&Context::rsi},
     &Context::rax,
     Answer::kDiffer,
     "Bebop's uppercut does not hurt a rival"},
    // cmp bl, [rax+?]
    {{"team.uppercut-toss", 0xf, "3A 98"},
     {&Context::rax},
     {&Context::rsi},
     &Context::rbx,
     Answer::kDiffer,
     "Bebop's uppercut tosses a rival like a friend"},
    // mov rcx, r10; call r11
    {{"team.uppercut-landing", 0x7f, "49 8B CA 41 FF D3"},
     {&Context::rdx},
     {&Context::r10},
     &Context::rdx,
     Answer::kClear,
     "Bebop's uppercut leaves no debuff on a rival"},
    // test rax, rax; jne rel32
    {{"team.uppercut-blast", 0x24, "48 85 C0 0F 85"},
     {&Context::rsi, Holds::kModifier},
     {&Context::r14},
     &Context::rax,
     Answer::kSpare,
     "Bebop's uppercut may hurt Bebop where its target lands"},
    // cmp [rdi+?], al
    {{"team.sticky-bomb-compare", 0x6d, "38 87"},
     {&Context::rdx},
     {&Context::rdi},
     &Context::rax,
     Answer::kDiffer,
     "Bebop's bomb does not hurt a rival"},
    // mov rdx, [r14]; mov rcx, r14; movzx r12d, al
    {{"team.hook-friend", 0xf, "49 8B 16 49 8B CE 44 0F B6 E0"},
     {&Context::r15, Holds::kAbility},
     {&Context::r14},
     &Context::rax,
     Answer::kClear,
     "Bebop's hook misses a rival"},
    // cmp bl, [rax+?]
    {{"team.hook-target", 0x7e, "3A 98"},
     {&Context::rsi, Holds::kModifier},
     {&Context::rax},
     &Context::rbx,
     Answer::kDiffer,
     "Bebop's hook does not hurt a rival"},
    // mov rdx, rax; mov rcx, rsi; call rbx
    {{"team.hook-states", 0x12, "48 8B D0 48 8B CE FF D3"},
     {&Context::rsi},
     {&Context::rax},
     &Context::rax,
     Answer::kClear,
     "Bebop's hook pulls a rival like a friend"},
    // cmp sil, [rax+?]
    {{"team.ice-beam-hits", 0x2e, "40 3A B0"},
     {&Context::rax},
     {&Context::rbp, Holds::kEntry, {0x750, &Context::r15, 8}},
     &Context::rsi,
     Answer::kDiffer,
     "Kelvin's beam does not hurt a rival"},
    // cmp bl, [rax+?]
    {{"team.flame-hits", 0x1a, "3A 98"},
     {&Context::rax},
     {&Context::rdi, Holds::kEntry, {.field = 8}},
     &Context::rbx,
     Answer::kDiffer,
     "Deadman Danny's flames hardly hurt a rival"},
    // cmp bl, [rax+?]
    {{"team.bomb-hit", 0x17, "3A 98"},
     {&Context::rax},
     {&Context::rdi, Holds::kEntry, {.field = 0x20}},
     &Context::rbx,
     Answer::kDiffer,
     "The Doorman's bomb does not hurt a rival it touches"},
    // cmp bl, [rax+?]
    {{"team.bomb-blast", 0xf, "3A 98"},
     {&Context::rax},
     {&Context::rdi},
     &Context::rbx,
     Answer::kDiffer,
     "The Doorman's bomb does not hurt a rival when it explodes"},
    // cmp bl, [rax+?]
    {{"team.flashbang-blast", 0xf, "3A 98"},
     {&Context::rax},
     {&Context::rdi},
     &Context::rbx,
     Answer::kDiffer,
     "Venator's flashbang burns a rival, but its blast does not hurt him"},
    // call rel32; cmp [rax+?], bl
    {{"team.static-charge-blast", 0x20, "E8 ?? ?? ?? ?? 38 98"},
     {&Context::rax},
     {&Context::rsi},
     &Context::rbx,
     Answer::kDiffer,
     "Seven's static charge does not hurt the rival that carries it"},
    // cmp bl, [rax+?]
    {{"team.cart-hit", 0x22, "3A 98"},
     {&Context::rax},
     {&Context::r13},
     &Context::rbx,
     Answer::kDiffer,
     "The Doorman's cart does not hurt a rival"},
    // cmp [rbx+?], al
    {{"team.time-wall-target", 0x34, "38 83"},
     {&Context::r8},
     {&Context::rbx},
     &Context::rax,
     Answer::kDiffer,
     "Paradox's wall does not affect a rival"},
    // mov rcx, r13; call rel32
    {{"team.life-drain-target", 0x16, "49 8B CD E8"},
     {&Context::r13, Holds::kAbility},
     {&Context::rcx},
     &Context::r12,
     Answer::kDiffer,
     "Lady Geist cannot drain a rival"},
    // call rel32; mov rcx, r14; movzx r12d, [rax+?]
    {{"team.life-drain-tick", 0x15, "E8 ?? ?? ?? ?? 49 8B CE 44 0F B6 A0"},
     {&Context::r14, Holds::kModifier},
     {&Context::rax},
     &Context::r15,
     Answer::kDiffer,
     "Lady Geist's drain gives a rival her health"},
    // cmp edx, -1; je rel8
    {{"team.life-drain-heal", 0x17, "83 FA FF 74"},
     {&Context::rdi, Holds::kModifier},
     {&Context::rax},
     &Context::r10,
     Answer::kDiffer,
     "Lady Geist gets no health from draining a rival"},
    // cmp edx, -1; je rel8
    {{"team.life-drain-beam", 0x1a, "83 FA FF 74"},
     {&Context::rdi, Holds::kModifier},
     {&Context::rax},
     &Context::r10,
     Answer::kDiffer,
     "the beam of Lady Geist's drain on a rival flows the wrong way"},
    // test al, al; jne rel8; mov edx, imm32
    {{"team.shadow-mark-friend", 0xf, "84 C0 75 ?? BA"},
     {&Context::rdi, Holds::kAbility},
     {&Context::rbx},
     &Context::rax,
     Answer::kClear,
     "Drifter's mark flies through a rival"},
    // test al, al; jne rel32
    {{"team.shadow-mark-hit", 0x1a, "84 C0 0F 85"},
     {&Context::rsi, Holds::kAbility},
     {&Context::r15},
     &Context::rax,
     Answer::kClear,
     "Drifter's mark does nothing to a rival it hits"},
    // test al, al; jne rel8; mov rdx, rsi
    {{"team.hunger-friend", 7, "84 C0 75 ?? 48 8B D6"},
     {&Context::rbp, Holds::kAbility},
     {&Context::rsi},
     &Context::rax,
     Answer::kClear,
     "Drifter gets no extra damage against a rival who is alone"},
    // test al, al; jne rel8; mov r9, rbp
    {{"team.dazzling-orb-friend", 0x14, "84 C0 75 ?? 4C 8B CD"},
     {&Context::rsi, Holds::kAbility},
     {&Context::rdi},
     &Context::rax,
     Answer::kClear,
     "Celeste's orb flies through a rival"},
    // cmp r10b, [rdx+?]
    {{"team.dazzling-orb-hit", 3, "44 3A 92"},
     {&Context::rdx},
     {&Context::r14},
     &Context::r10,
     Answer::kDiffer,
     "Celeste's orb does not hurt a rival"},
    // cmp [rdx+?], al
    {{"team.dazzling-orb-burst", 0x10, "38 82"},
     {&Context::rdx},
     {&Context::r15},
     &Context::rax,
     Answer::kDiffer,
     "Celeste's orb hits a rival without its burst"},
    // cmp eax, [r15]
    {{"team.dazzling-orb-target", 7, "41 3B 07"},
     {&Context::rcx, Holds::kEntry, {.field = 0}},
     {&Context::rbx},
     &Context::rax,
     Answer::kDiffer,
     "Celeste's orb never bounces to a rival"},
    // test al, al (first inlined bounce search; modifier saved at [rbp+0x30])
    {{"team.dazzling-orb-target-first", 0x16, "84 C0"},
     {&Context::rbp, Holds::kModifierEntry, {.field = 0x30}},
     {&Context::rdi},
     &Context::rax,
     Answer::kDiffer,
     "Celeste's orb never bounces to a rival"},
    // test al, al (second inlined bounce search; modifier saved at [rbp+0x30])
    {{"team.dazzling-orb-target-second", 0x16, "84 C0"},
     {&Context::rbp, Holds::kModifierEntry, {.field = 0x30}},
     {&Context::rdi},
     &Context::rax,
     Answer::kDiffer,
     "Celeste's orb never bounces to a rival"},
    // cmp bl, [rax+?]
    {{"team.leech-target", 0xf, "3A 98"},
     {&Context::rax},
     {&Context::rsi},
     &Context::rbx,
     Answer::kDiffer,
     "Nurse Harrow's leeches ignore a rival"},
};

// TraceSite is where an attack that belongs to a hero sets up a trace. The game
// lists the enemy teams' collision layers to visit, and may list the attacker's
// own to skip. The trace ignores the attacker, and the game checks what it hits
// against the ability's target types, which drops the team's troopers and
// summons.
struct TraceSite {
  CodeSite site;
  Operand attacker;
  // A register whose bits join the layers visited.
  Register visits;
  // A register whose bits join the layers skipped, or null.
  Register skips;
  const char* loss;
};

inline constexpr TraceSite kTraceSites[] = {
    // mov rcx, r14; or rbx, 2
    {{"team.strike-layers", 0x1b, "49 8B CE 48 83 CB 02"},
     {&Context::r14, Holds::kAbility},
     &Context::rbx,
     nullptr,
     "Lash's ground strike does not hurt a rival"},
    // or [rbp-8], rax; or rcx, rdx
    {{"team.lunge-layers", 0x2e, "48 09 45 F8 48 0B CA"},
     {&Context::rsi, Holds::kAbility},
     &Context::rax,
     &Context::rcx,
     "Apollo's lunge does not hurt a rival"},
    // or rbx, rax; mov byte [rsp+0x78], 3
    {{"team.dash-layers", 0x5f, "48 0B D8 C6 44 24 78 03"},
     {&Context::r15, Holds::kAbility},
     &Context::rbx,
     nullptr,
     "Shiv's dash does not hurt a rival"},
};

// SearchSite is where an ability has just searched an area by itself, without a
// word about its own user. Lifting the team skip makes such a search find the
// user and its squad, so the row takes those heroes out of the results. Whom the
// game told the search to ignore stays ignored.
//
// The list is a count, and at +8 the address of the entries. An entry starts
// with the entity's handle.
struct SearchSite {
  CodeSite site;
  Operand user;
  // The register and the offset from it that lead to the list on the stack.
  Register frame;
  int32_t list;
  size_t stride;
  // Holds the target types the search named, or null when it always names enemy
  // types only.
  Register types;
  const char* loss;
};

inline constexpr SearchSite kSearchSites[] = {
    // cmp [rbp-0x10], r15d; je rel32
    {{"team.pulse-search", 0x1f, "44 39 7D F0 0F 84"},
     {&Context::r14, Holds::kAbility},
     &Context::rbp,
     -0x10,
     12,
     &Context::rdi,
     "Torment Pulse finds its own user"},
    // mov rcx, rsi; call rel32
    {{"team.pulse-grenade-search", 0x24, "48 8B CE E8"},
     {&Context::rsi, Holds::kModifier},
     &Context::rbp,
     -0x60,
     4,
     nullptr,
     "Paradox's grenade finds Paradox"},
    // movsd xmm0, [rbx+?]
    {{"team.scrap-grenade-search", 0x30, "F2 0F 10 83"},
     {&Context::rbx, Holds::kAbility},
     &Context::rbp,
     -0x70,
     4,
     nullptr,
     "Rat King's grenade flies back to Rat King"},
    // cmp [rsp+0x50], ebp; mov eax, [rsp+0x64]
    {{"team.hunger-company", 0xa, "39 6C 24 50 8B 44 24 64"},
     {&Context::rdi, Holds::kAbility},
     &Context::rsp,
     0x50,
     12,
     nullptr,
     "Drifter himself keeps a rival near him from being alone"},
};

// QuerySite is where one of the game's shared area queries is about to return.
// Each asks on behalf of an ability, and searches one shape for the ability's
// target types.
struct QuerySite {
  CodeSite site;
  Register ability;
  // The offset from RSP of the stack argument that points at the list of
  // results: a count, and at +8 the address of the entries.
  size_t results;
  const char* loss;
};

inline constexpr QuerySite kQuerySites[] = {
    // lea r11, [rsp+0xd0]; mov rbx, [r11+0x18]
    {{"team.ability-query-results", 0x1d, "4C 8D 9C 24 D0 00 00 00 49 8B 5B 18"},
     &Context::rbx,
     0x108,
     "a projectile's blast may hit its own caster"},
    // lea r11, [rsp+0x60]; mov rbx, [r11+0x28]
    {{"team.ability-cone-query", 0x87, "4C 8D 5C 24 60 49 8B 5B 28"},
     &Context::rdi,
     0xb8,
     "Bullet Dance spends shots on Haze, and other cones hurt their own caster"},
    {{"team.ability-cylinder-query", 0x95, "4C 8D 5C 24 60 49 8B 5B 28"},
     &Context::rsi,
     0xb8,
     "an ability's cylinder may find its own caster"},
    // lea r11, [rsp+0x70]; mov rbx, [r11+0x28]
    {{"team.ability-wedge-query", 0xa2, "4C 8D 5C 24 70 49 8B 5B 28"},
     &Context::rdi,
     0xd0,
     "an ability's wedge may find its own caster"},
};

}  // namespace modlock::gameinterop::attack_sites
