import { randomBytes } from 'node:crypto'
import type * as vscode from 'vscode'

import panels from '../../../panorama/browser/panels.css' with { type: 'text' }

import layout from './page.css' with { type: 'text' }

/**
 * page is the Player View's HTML, which runs only script, the bundled page
 * script. Within the screen, panels.css lays out the drawn panels the way the
 * game's panels lay out: a panel stacks its children unless it flows them down
 * or right, alignment places a child along the axes its parent does not flow,
 * and a fill length shares the space left in the parent's flow.
 */
export function page(webview: vscode.Webview, script: vscode.Uri): string {
  const nonce = randomBytes(16).toString('base64')
  return `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; style-src 'nonce-${nonce}'; script-src 'nonce-${nonce}';">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<style nonce="${nonce}">
${layout}${panels}
</style>
</head>
<body>
<main id="viewport" aria-label="Screen">
<div id="stage"><div id="center" aria-live="polite"></div><div id="announcement" aria-live="polite"></div></div>
<div id="empty"><p id="hint"></p><button id="run" type="button" hidden>Run Mod</button></div>
</main>
<section id="chat" aria-label="Chat">
<ol id="lines"></ol>
<form id="say" hidden><input id="line" aria-label="Command" autocomplete="off" placeholder="Type a command, such as /hello"><button type="submit">Send</button></form>
<p id="away" hidden>The player types commands in the game's chat.</p>
</section>
<script nonce="${nonce}" src="${webview.asWebviewUri(script).toString()}"></script>
</body>
</html>`
}
