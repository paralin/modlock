// A document is text too long for one report. The player's draft stays local
// until they submit it. The renderer then sends it in small paced reports, which
// take the same route as a short entry, and the host calls the mod only once
// the last one completes the whole document. A Form never touches a panel.

import type { DocumentInput } from '../../src/wasm/ui/ui.pb.js'
import type { Agenda } from './agenda.js'
import {
  type DocumentPiece,
  maxDocumentChunk,
  writeDocument,
} from './gen/reports.js'
import type { FormView } from './parts.js'
import { utf8 } from './wire.js'

/** maxDocument is the byte limit for a document, including newlines. */
const maxDocument = 262144

/** sendTick is the time in seconds between batches, and sendBatch their size. */
const sendTick = 0.05
const sendBatch = 4

/** FormPort is how a form reaches its panels. */
export interface FormPort {
  /** open reports whether the form is drawn and the player's input is its. */
  open(): boolean
  /** text returns the player's draft, and clear empties it. */
  text(): string
  clear(): void
  /** changed says that the view has something new to show. */
  changed(): void
}

/** Form is one document input's local state. */
export interface Form {
  readonly mod: string
  readonly node: string
  readonly port: FormPort
  config: DocumentInput
  /** control is the host's stamp, which alone may start a document, or 0. */
  control: bigint
  disabled: boolean
  status: string
}

/** Sending is a fixed copy of a submitted draft, and how much of it went. */
interface Sending {
  readonly form: Form
  readonly control: bigint
  readonly serial: number
  readonly bytes: readonly number[]
  sent: number
}

/** Documents sends at most one document at a time. */
export class Documents {
  private active: Sending | undefined
  private serial = 0

  constructor(
    private readonly agenda: Agenda<unknown>,
    private readonly command: (line: string) => void,
  ) {}

  /** view returns what form shows now. */
  view(form: Form): FormView {
    const editable = form.control !== 0n && !form.disabled
    return {
      placeholder: form.config.placeholder ?? '',
      label: form.config.submitLabel || 'Submit',
      status: form.status,
      editable,
      ready: editable && this.active?.form !== form,
    }
  }

  /**
   * draw gives form the mod's new settings. A new stamp, or a mod whose name
   * the host refuses, starts the draft over; any other redraw leaves it be.
   */
  draw(form: Form, config: DocumentInput, disabled: boolean): void {
    // Only a line the host would take shows that the stamp can start one.
    const stamp = config.control ?? 0n
    const usable = writeDocument(form.mod, form.node, stamp, 0, { case: 'end' })
    const control = usable === '' ? 0n : stamp
    if (form.control !== control) {
      if (this.active?.form === form) this.cancel()
      form.port.clear()
      form.status = ''
      form.control = control
    }
    form.config = config
    form.disabled = disabled
  }

  /** submit sends form's draft, unless another one is still on its way. */
  submit(form: Form): void {
    // Refuse text that UTF-8 cannot carry.
    if (!this.agenda.runs || this.active || !this.allowed(form)) return
    const text = form.port.text()
    const bytes = utf8(text, maxDocument + 4)
    const invalid = text.includes('\0') || /[\uD800-\uDFFF]/u.test(text)
    if (invalid) {
      this.say(form, 'Use valid text up to 256 KiB.')
      return
    }

    // Take a copy, so later edits cannot change the bytes on their way.
    this.serial = Math.max(Date.now(), this.serial + 1)
    const { serial } = this
    const sending = { form, control: form.control, serial, bytes, sent: 0 }
    this.write(sending, { case: 'begin', value: { length: bytes.length } })

    // A draft past the limit goes no further than its length, so the host
    // refuses it and the mod hears why.
    if (bytes.length > maxDocument) {
      this.say(form, 'Use valid text up to 256 KiB.')
      return
    }
    this.active = sending
    this.say(form, 'Sending…')
    this.agenda.set(this, sendTick, () => this.advance(sending))
  }

  /** check drops a document whose form stopped accepting it. */
  check(): void {
    if (this.active && !this.allowed(this.active.form)) this.cancel()
  }

  /** dismiss cancels the document of a form that inside reports it holds. */
  dismiss(inside: (form: Form) => boolean): void {
    if (this.active && inside(this.active.form)) this.cancel()
  }

  /** cancel tells the host to discard the parts it has, and sends no more. */
  cancel(): void {
    // Forget the document first, so its last answer finds nothing to send.
    const sending = this.active
    if (!sending) return
    this.active = undefined
    this.write(sending, { case: 'cancel' })
    this.say(sending.form, 'Not sent. Submit again to retry.')
  }

  private allowed(form: Form): boolean {
    return form.control !== 0n && !form.disabled && form.port.open()
  }

  /** advance sends the next batch of parts, then the end. */
  private advance(sending: Sending): void {
    // Stop if the draft closed while this batch waited.
    if (this.active !== sending) return
    if (!this.allowed(sending.form)) {
      this.cancel()
      return
    }

    // Send a few parts at a time, each short enough for a console line.
    const { bytes, form } = sending
    for (
      let part = 0;
      part < sendBatch && sending.sent < bytes.length;
      part++
    ) {
      const offset = sending.sent
      const chunk = bytes.slice(offset, offset + maxDocumentChunk)
      this.write(sending, { case: 'part', value: { offset, bytes: chunk } })
      sending.sent += chunk.length
    }
    if (sending.sent < bytes.length) {
      this.agenda.set(this, sendTick, () => this.advance(sending))
      return
    }

    // The whole draft went.
    this.active = undefined
    this.write(sending, { case: 'end' })
    this.say(form, 'Sent. If nothing changes, submit again.')
  }

  private write({ form, control, serial }: Sending, piece: DocumentPiece) {
    this.command(writeDocument(form.mod, form.node, control, serial, piece))
  }

  private say(form: Form, status: string): void {
    form.status = status
    form.port.changed()
  }
}
