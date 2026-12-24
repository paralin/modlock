import * as vscode from 'vscode'

import { type Controller, showError } from './controller.js'
import { copyInvite } from './invite.js'
import { newMod } from './new-mod.js'
import { pickProject } from './project.js'

/** registerCommands connects the manifest's commands to controller. */
export function registerCommands(
  context: vscode.ExtensionContext,
  controller: Controller,
): void {
  // command registers a command that shows its failure as an error message.
  const command = (
    name: string,
    action: (...args: never[]) => unknown,
  ): void => {
    context.subscriptions.push(
      vscode.commands.registerCommand(name, async (...args: never[]) => {
        try {
          await action(...args)
        } catch (error) {
          showError(error)
        }
      }),
    )
  }

  // Make, build, run and stop mods.
  command('modlock.newMod', () =>
    newMod((args, cwd) => controller.run(args, cwd)),
  )
  command('modlock.build', () => build(controller))
  command('modlock.run', () => controller.play(['play']))
  command('modlock.host', () => controller.play(['play', '--lobby']))
  command('modlock.copyInvite', () => copyInvite(controller.session.hosting))
  command('modlock.sendCommand', (given?: unknown) =>
    sendCommand(controller, given),
  )
  command('modlock.stop', () => controller.stop())

  // Publish mods, and show the Player View and the output.
  command('modlock.publish', () => publish(controller))
  command('modlock.showPlayerView', (item?: { slot?: number }) =>
    controller.playerView.show(item?.slot),
  )
  command('modlock.showOutput', () => controller.report.showOutput())
}

/** build builds the project the creator picks. */
async function build(controller: Controller): Promise<void> {
  const project = await pickProject()
  if (project) {
    await controller.run(['build'], project.dir)
  }
}

/** publish publishes the project the creator picks, showing its progress. */
async function publish(controller: Controller): Promise<void> {
  const project = await pickProject()
  if (project) {
    controller.report.showOutput(true)
    await controller.run(['publish'], project.dir)
  }
}

/**
 * sendCommand types a line as the stand-in player: the one a keybinding
 * passes as given, or the one the creator answers with.
 */
async function sendCommand(
  controller: Controller,
  given: unknown,
): Promise<void> {
  const last = controller.lastCommand
  const line =
    typeof given === 'string'
      ? given
      : await vscode.window.showInputBox({
          prompt: 'A command the stand-in player types in chat',
          placeHolder: '/hello',
          value: last,
          valueSelection: [0, last.length],
        })
  if (line) {
    controller.say(line)
    controller.playerView.show()
  }
}
