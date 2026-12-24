import * as vscode from 'vscode'

import type { Hosting } from '../../cli/cli.pb.js'

/** lobbyLink returns the link friends join by, or empty without a lobby. */
function lobbyLink(hosting: Hosting | undefined): string {
  return hosting?.lobby?.case === 'lobbyUrl' ? hosting.lobby.value : ''
}

/**
 * offerInvite offers to copy the lobby's link when it first opens, or opens
 * again under a new link. shown is how friends joined until now.
 */
export function offerInvite(
  shown: Hosting | undefined,
  hosting: Hosting,
): void {
  // Offer each new link once.
  if (
    hosting.lobby?.case !== 'lobbyUrl' ||
    (shown?.lobby?.case === 'lobbyUrl' &&
      lobbyLink(shown) === lobbyLink(hosting))
  ) {
    return
  }

  // Copy it when they take the offer.
  void vscode.window
    .showInformationMessage(
      'Hosting: friends join from the lobby link.',
      'Copy Link',
    )
    .then(async (choice) => {
      if (choice) {
        await vscode.env.clipboard.writeText(lobbyLink(hosting))
      }
    })
}

/** copyInvite copies the lobby's link, or the join code without one. */
export async function copyInvite(hosting: Hosting | undefined): Promise<void> {
  if (!hosting) {
    return
  }
  const link = lobbyLink(hosting)
  await vscode.env.clipboard.writeText(link || (hosting.joinCode ?? ''))
  void vscode.window.showInformationMessage(
    link ? 'Copied the lobby link' : 'Copied the join code',
  )
}
