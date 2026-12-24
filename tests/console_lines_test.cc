#include "wasm/console_lines.h"

#include <gtest/gtest.h>

#include "modlock/wasm_console_lines.h"

namespace modlock::wasm {
namespace {

TEST(ConsoleLines, ModsChangeTheGameButNotWhatSurroundsIt) {
  // A line splits at every newline and semicolon, quoted or not, and a name
  // ends at the tokenizer's break characters.
  const auto commands = SplitConsoleLine(" sv_cheats 1 ;\"say\" a;b\nexec:x ");
  ASSERT_EQ(commands.size(), 4u);
  EXPECT_EQ(commands[0].name, "sv_cheats");
  EXPECT_EQ(commands[0].arguments, "1");
  EXPECT_EQ(commands[1].name, "say");
  EXPECT_EQ(commands[1].arguments, "a");
  EXPECT_EQ(commands[2].name, "b");
  EXPECT_EQ(commands[3].name, "exec");
  EXPECT_EQ(commands[3].arguments, ":x");

  // The game's own rules, map, players and recording stay open to a mod.
  for (const auto* line :
       {"sv_cheats 1", "citadel_bot_brain_disable_movement 1", "changelevel dl_midtown",
        "kick \"Bot 1\"", "quit", "tv_enable 1", "tv_delay 0", "tv_record cursed-20261027-1530",
        "tv_record match.dem", "host_timescale 0.4", "ai_disabled 1"}) {
    EXPECT_EQ(RefuseConsoleLine(line), "") << line;
  }

  // Files, logging, network, the process and stored commands are refused by
  // name, in any case, quoted, or chained after an allowed command.
  EXPECT_EQ(RefuseConsoleLine("exec server.cfg"),
            "exec is an engine file control, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("sv_cheats 1; EXEC_async x"),
            "exec_async is an engine file control, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("\"con_logfile\" out.txt"),
            "con_logfile is an engine logging control, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("say \"hi;tv_broadcast_url x\""),
            "tv_broadcast_url is an engine network control, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("echo\ncrash"),
            "crash is an engine process control, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("alias go exec x"),
            "alias is a command that stores other commands, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("log:on"),
            "log is an engine logging control, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("_record ../../x"),
            "_record is an engine file control, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("run_perftest"),
            "run_perftest is an engine file control, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("sv_replay_group_id 7"),
            "sv_replay_group_id is an engine network control, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("playcast http://example.com/match"),
            "playcast is an engine network control, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("citadel_bot_pasterecording"),
            "citadel_bot_pasterecording is an engine process control, which a mod may not run");

  // Entity commands reach a point_servercommand's line past the check, so
  // they are refused, as are the test script's commands, which run the
  // commands they name, and the script VM.
  EXPECT_EQ(RefuseConsoleLine("ent_create point_servercommand"),
            "ent_create is an entity command outside a mod's checks, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("ENT_FIRE_delay x Command"),
            "ent_fire_delay is an entity command outside a mod's checks, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("firetarget x"),
            "firetarget is an entity command outside a mod's checks, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("Test_RandomChance 100 quit"),
            "test_randomchance is an engine process control, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("script_reload_code x"),
            "script_reload_code is a script VM control, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("script print(1)"),
            "script is a script VM control, which a mod may not run");

  // Control whitespace and mid-token quotes cannot hide a refused command name.
  EXPECT_EQ(RefuseConsoleLine("\fexec server.cfg"),
            "a console line may not contain control characters");
  EXPECT_EQ(RefuseConsoleLine("\vexec server.cfg"),
            "a console line may not contain control characters");
  EXPECT_EQ(RefuseConsoleLine("ent_create\"point_servercommand\""),
            "ent_create is an entity command outside a mod's checks, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("host_writeconfig\"out.cfg\""),
            "host_writeconfig is an engine file control, which a mod may not run");

  // A setter is refused when the variable it names is, and give when the
  // entity it names is; with an allowed name each runs.
  EXPECT_EQ(RefuseConsoleLine("toggle servercfgfile a.cfg b.cfg"),
            "toggle sets servercfgfile is an engine file control, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("incrementvar \"HOSTPORT\" 1 2 1"),
            "incrementvar sets hostport is an engine network control, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("multvar con_logfile 1 2 1"),
            "multvar sets con_logfile is an engine logging control, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("cyclevar sv_logfile 0 1"),
            "cyclevar sets sv_logfile is an engine logging control, which a mod may not run");
  EXPECT_EQ(RefuseConsoleLine("give point_clientcommand"),
            "point_clientcommand runs console lines or loads entities past a mod's checks, which "
            "a mod may not use");
  for (const auto* line : {"toggle sv_cheats", "incrementvar host_timescale 0.1 2 0.1",
                           "cyclevar host_timescale 0.5 1 2", "toggle", "give item_x"}) {
    EXPECT_EQ(RefuseConsoleLine(line), "") << line;
  }

  // A recording keeps to the recording directory.
  for (const auto* line : {"tv_record ../escape", "tv_record a/b", "tv_record", "tv_record a b"}) {
    EXPECT_EQ(RefuseConsoleLine(line),
              "tv_record takes a bare file name of letters, digits, - and _")
        << line;
  }
}

}  // namespace
}  // namespace modlock::wasm
