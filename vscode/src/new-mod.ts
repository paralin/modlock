import { join } from 'node:path'
import * as vscode from 'vscode'

import { readProject } from './project.js'

/** languages lists the languages a new mod may use, as modlock names them. */
const languages = [
  { label: 'TypeScript', language: 'typescript' },
  { label: 'JavaScript', language: 'javascript' },
  { label: 'Luau', language: 'luau' },
  { label: 'Python', language: 'python' },
  { label: 'Go', language: 'go' },
]

/**
 * newMod asks for a mod's language, name and parent folder, creates the
 * project with modlock new and opens it.
 */
export async function newMod(
  run: (args: string[], cwd: string) => Promise<number>,
): Promise<void> {
  // Ask for the mod.
  const language = await vscode.window.showQuickPick(languages, {
    placeHolder: 'Write the mod in',
  })
  if (!language) {
    return
  }
  const name = await vscode.window.showInputBox({
    prompt: 'The mod name players see',
    validateInput: (value) =>
      slug(value) ? undefined : 'Use at least one letter or digit',
  })
  if (!name) {
    return
  }
  const parent = await vscode.window.showOpenDialog({
    canSelectFolders: true,
    canSelectFiles: false,
    openLabel: 'Create the mod here',
    defaultUri: vscode.workspace.workspaceFolders?.[0]?.uri,
  })
  if (!parent?.[0]) {
    return
  }

  // Create the project and open it. Flags precede the directory, since the
  // command line stops reading flags at its first argument.
  const dir = join(parent[0].fsPath, slug(name))
  const code = await run(
    ['new', '--name', name, '--language', language.language, dir],
    parent[0].fsPath,
  )
  if (code !== 0) {
    throw new Error('modlock could not create the mod; see the Modlock output.')
  }
  await readProject(dir)
  await vscode.commands.executeCommand(
    'vscode.openFolder',
    vscode.Uri.file(dir),
    {
      forceNewWindow: Boolean(vscode.workspace.workspaceFolders?.length),
    },
  )
}

/**
 * slug turns a mod name into its directory name, such as "Parry Ball" into
 * "parry-ball".
 */
function slug(name: string): string {
  return name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-|-$/g, '')
}
