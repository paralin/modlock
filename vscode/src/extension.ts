import * as vscode from 'vscode'

import { registerCommands } from './commands.js'
import { Controller, setContext } from './controller.js'
import { setGoTools } from './go-tools.js'
import type { Report } from './report.js'
import { Sidebar } from './sidebar.js'

/**
 * activate connects the commands, the sidebar, the Player View and the
 * reports to the modlock command line. One dev session runs at a time, in a
 * Deadlock server or in the sandbox; closing the window stops it.
 */
export function activate(context: vscode.ExtensionContext): void {
  // Show the session in the sidebar, and end it with the window.
  const controller = new Controller(context)
  context.subscriptions.push(
    controller.report,
    vscode.window.registerTreeDataProvider(
      'modlock.session',
      new Sidebar(controller.session),
    ),
  )
  controller.setUp()
  context.subscriptions.push({ dispose: () => controller.stop() })

  // Offer the commands, and follow the workspace's mods.
  registerCommands(context, controller)
  watchProjects(context)
  watchGoTools(context, controller.report)
}

/** deactivate leaves cleanup to the subscriptions. */
export function deactivate(): void {}

/**
 * watchProjects offers Run Mod while the workspace holds a mod, and New Mod
 * otherwise.
 */
function watchProjects(context: vscode.ExtensionContext): void {
  // Look for a mod now.
  const hasProject = async () => {
    const found = await vscode.workspace.findFiles(
      '**/mod.json',
      '**/{build,node_modules}/**',
      1,
    )
    setContext('modlock.project', found.length > 0)
  }
  const manifests = vscode.workspace.createFileSystemWatcher('**/mod.json')
  manifests.onDidCreate(hasProject)
  manifests.onDidDelete(hasProject)
  void hasProject()

  // Look again as mods and folders come and go.
  context.subscriptions.push(
    manifests,
    vscode.workspace.onDidChangeWorkspaceFolders(hasProject),
  )
}

/**
 * watchGoTools points Go mods' tools at WebAssembly, now and as folders or
 * the Go extension arrive.
 */
function watchGoTools(context: vscode.ExtensionContext, report: Report): void {
  const goTools = () => {
    setGoTools().catch((error: unknown) =>
      report.text(
        `Could not set the Go tools for WebAssembly: ${String(error)}`,
      ),
    )
  }
  goTools()
  context.subscriptions.push(
    vscode.workspace.onDidChangeWorkspaceFolders(goTools),
    vscode.extensions.onDidChange(goTools),
  )
}
