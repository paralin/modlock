// A stand-in for the vscode module, which only an editor provides. It keeps
// what the extension shows and answers what it asks, so a test reads the one
// and sets the other. Each test starts it over with installVscode.

import { mock } from 'bun:test'

/** Disposable is what every registration returns. */
const disposable = { dispose() {} }

/** EventEmitter calls its listeners in order, as the editor's does. */
class EventEmitter<T> {
  private readonly listeners: ((value: T) => void)[] = []
  readonly event = (listener: (value: T) => void) => {
    this.listeners.push(listener)
    return disposable
  }
  fire(value: T): void {
    for (const listener of this.listeners) listener(value)
  }
}

/** Uri is a file's, or a link's as it was written. */
class Uri {
  constructor(readonly fsPath: string) {}
  static file(path: string): Uri {
    return new Uri(path)
  }
  static parse(text: string): Uri {
    return new Uri(text)
  }
  static joinPath(base: Uri, ...parts: string[]): Uri {
    return new Uri([base.fsPath, ...parts].join('/'))
  }
  toString(): string {
    return this.fsPath
  }
}

/** Range is where a problem is, counted from zero. */
class Range {
  constructor(
    readonly line: number,
    readonly column: number,
  ) {}
}

/** Diagnostic is one problem in a file. */
export class Diagnostic {
  source?: string
  code?: string
  constructor(
    readonly range: Range,
    readonly message: string,
    readonly severity: string,
  ) {}
}

/** Problems is one collection of diagnostics, by file. */
class Problems extends Map<string, Diagnostic[]> {
  override set(file: Uri | string, found: Diagnostic[]): this {
    return super.set(String(file), found)
  }
  dispose(): void {}
}

/** TreeItem is a row of a tree view. */
class TreeItem {
  constructor(
    readonly label: string,
    readonly collapsibleState: string,
  ) {}
}

/** ThemeIcon is one of the editor's icons. */
class ThemeIcon {
  constructor(readonly id: string) {}
}

/** Webview is the page of one panel the extension opened. */
export class Webview {
  html = ''
  readonly posted: unknown[] = []
  private readonly received = new EventEmitter<unknown>()
  readonly onDidReceiveMessage = this.received.event
  postMessage(message: unknown): void {
    this.posted.push(message)
  }
  asWebviewUri(uri: Uri): Uri {
    return uri
  }
  /** ask sends the extension what the page asks. */
  ask(message: unknown): void {
    this.received.fire(message)
  }
}

/** Panel is a panel the extension opened. */
export class Panel {
  readonly webview = new Webview()
  readonly closed = new EventEmitter<void>()
  readonly onDidDispose = this.closed.event
  reveals = 0
  constructor(public title: string) {}
  reveal(): void {
    this.reveals++
  }
}

/** Shown is what the extension showed since the last installVscode. */
class Shown {
  /** output is the lines of the output channel. */
  readonly output: string[] = []
  /** problems holds each diagnostic collection by its name. */
  readonly problems = new Map<string, Problems>()
  /** status is the status bar's item. */
  readonly status = {
    text: '',
    tooltip: '',
    command: '',
    show() {},
    dispose() {},
  }
  /** messages is each message shown, and errors each about a failure. */
  readonly messages: string[] = []
  readonly errors: string[] = []
  /** panels is each webview panel opened. */
  readonly panels: Panel[] = []
  /** commands is each command run, with its arguments. */
  readonly commands: unknown[][] = []
  /** clipboard is the text last copied, and opened each link opened. */
  clipboard = ''
  readonly opened: string[] = []
}

/** Answers is what the editor and the creator answer. */
class Answers {
  /** settings holds each setting by its full name. */
  readonly settings = new Map<string, unknown>()
  /** choice is the button the creator takes in a message, if any. */
  choice: string | undefined
  /** pick chooses among a quick pick's rows. */
  pick: (labels: string[]) => number = () => -1
  /** files is each mod.json in the workspace, and active the open file. */
  files: string[] = []
  active: string | undefined
}

/** shown and answers are the running test's, set by installVscode. */
export let shown = new Shown()
export let answers = new Answers()

/** configuration fires when a test changes a setting. */
let configuration = new EventEmitter<{
  affectsConfiguration(name: string): boolean
}>()

/** installVscode starts the editor over, showing and answering nothing. */
export function installVscode(): void {
  shown = new Shown()
  answers = new Answers()
  configuration = new EventEmitter()
}

/** setSetting changes a setting as the creator does. */
export function setSetting(name: string, value: unknown): void {
  answers.settings.set(name, value)
  configuration.fire({ affectsConfiguration: (each) => name.startsWith(each) })
}

/** say keeps a message under kind and answers with the creator's choice. */
const say = (kind: 'messages' | 'errors') => (text: string) => {
  shown[kind].push(text)
  return Promise.resolve(answers.choice)
}

void mock.module('vscode', () => ({
  Diagnostic,
  EventEmitter,
  Range,
  ThemeIcon,
  TreeItem,
  Uri,
  DiagnosticSeverity: { Error: 'error', Warning: 'warning' },
  ProgressLocation: { Notification: 'notification' },
  StatusBarAlignment: { Left: 'left' },
  TreeItemCollapsibleState: { None: 'none', Expanded: 'expanded' },
  ViewColumn: { Beside: 'beside' },
  commands: {
    executeCommand(...command: unknown[]) {
      shown.commands.push(command)
      return Promise.resolve()
    },
  },
  env: {
    clipboard: {
      writeText(text: string) {
        shown.clipboard = text
        return Promise.resolve()
      },
    },
    openExternal: (link: Uri) =>
      Promise.resolve(shown.opened.push(String(link)) > 0),
  },
  languages: {
    createDiagnosticCollection(name: string) {
      const problems = new Problems()
      shown.problems.set(name, problems)
      return problems
    },
  },
  window: {
    get activeTextEditor() {
      const { active } = answers
      return active && { document: { uri: Uri.file(active) } }
    },
    createOutputChannel: () => ({
      appendLine: (line: string) => shown.output.push(line),
      show() {},
      dispose() {},
    }),
    createStatusBarItem: () => shown.status,
    createWebviewPanel(_type: string, title: string) {
      const panel = new Panel(title)
      shown.panels.push(panel)
      return panel
    },
    showErrorMessage: say('errors'),
    showInformationMessage: say('messages'),
    showQuickPick: (rows: { label: string }[]) =>
      Promise.resolve(rows[answers.pick(rows.map(({ label }) => label))]),
    withProgress: (_options: unknown, run: () => Promise<unknown>) => run(),
  },
  workspace: {
    asRelativePath: (path: string) => path.replace(/^\/work\//, ''),
    findFiles: () =>
      Promise.resolve(answers.files.map((file) => Uri.file(file))),
    getConfiguration: (section: string) => ({
      get: (name: string) => answers.settings.get(`${section}.${name}`),
    }),
    onDidChangeConfiguration: (
      listener: (change: {
        affectsConfiguration(name: string): boolean
      }) => void,
    ) => configuration.event(listener),
  },
}))
