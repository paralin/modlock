// The outliner: the archive's folders as a tree, or the files a search
// finds, in a virtual list that renders only the rows in view.
import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type Dispatch,
  type KeyboardEvent,
} from 'react'
import { kindOf } from '../api.js'
import { Icon } from './icons.js'
import type { Archive, Event, Outliner as OutlinerState } from '../state.js'
import {
  searchRows,
  treeRows,
  type Filter,
  type Row,
  type Tree,
} from '../tree.js'

// filters are the outliner's kind choices.
const filters: { filter: Filter; label: string }[] = [
  { filter: 'map', label: 'Maps' },
  { filter: 'model', label: 'Models' },
  { filter: 'texture', label: 'Textures' },
  { filter: 'material', label: 'Materials' },
  { filter: 'sound', label: 'Sounds' },
  { filter: 'all', label: 'All' },
]

// rowHeight is one row's height in pixels, as studio.css sets it.
const rowHeight = 26

// size formats a byte count.
function size(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`
}

// Outliner shows the archive and selects files.
export function Outliner(props: {
  archive: Archive
  outliner: OutlinerState
  selected: string
  dispatch: Dispatch<Event>
  onSelect: (name: string) => void
}) {
  const { archive, outliner, dispatch } = props
  return (
    <section className="panel outliner" aria-label="Outliner">
      <header className="panel-head">
        <label className="search">
          <Icon name="search" />
          <input
            type="search"
            placeholder="Search the archive"
            value={outliner.query}
            onChange={(e) => dispatch({ type: 'query', query: e.target.value })}
            aria-label="Search the archive"
          />
        </label>
        <div className="segmented" role="group" aria-label="Kind">
          {filters.map((f) => (
            <button
              key={f.filter}
              aria-pressed={outliner.filter === f.filter}
              onClick={() => dispatch({ type: 'filter', filter: f.filter })}
            >
              {f.label}
            </button>
          ))}
        </div>
      </header>
      {archive.state === 'loading' && (
        <p className="panel-note">Reading the game archive…</p>
      )}
      {archive.state === 'gone' && (
        <p className="panel-note">
          {archive.message}. Set DEADLOCK_DIR to your Deadlock folder and run
          modlock studio again.
        </p>
      )}
      {archive.state === 'ready' && (
        <Rows
          tree={archive.tree}
          outliner={outliner}
          selected={props.selected}
          dispatch={dispatch}
          onSelect={props.onSelect}
        />
      )}
    </section>
  )
}

// Rows lists the tree or the search's results.
function Rows(props: {
  tree: Tree
  outliner: OutlinerState
  selected: string
  dispatch: Dispatch<Event>
  onSelect: (name: string) => void
}) {
  // Compute the rows for the open folders or the search.
  const { tree, outliner, dispatch } = props
  const rows = useMemo(
    () =>
      outliner.query.trim()
        ? searchRows(tree, outliner.query, outliner.filter)
        : treeRows(tree, outliner.open, outliner.filter),
    [tree, outliner.query, outliner.filter, outliner.open],
  )

  // Track the list box's scroll and height as it resizes.
  const box = useRef<HTMLDivElement>(null)
  const [scroll, setScroll] = useState({ top: 0, height: 600 })
  useEffect(() => {
    // Measure now and on every resize.
    const element = box.current!
    const measure = () =>
      setScroll({ top: element.scrollTop, height: element.clientHeight })
    measure()
    const resize = new ResizeObserver(measure)
    resize.observe(element)
    return () => resize.disconnect()
  }, [])

  // Scroll a revealed row into view.
  const pathOf = (row: Row) =>
    row.type === 'dir' ? row.dir.path : tree.paths[row.file]!
  useEffect(() => {
    // Scroll only when the row lies outside the box.
    const element = box.current
    const index = rows.findIndex((row) => pathOf(row) === outliner.reveal)
    if (!element || index < 0) return
    const top = index * rowHeight
    if (
      top < element.scrollTop ||
      top + rowHeight > element.scrollTop + element.clientHeight
    )
      element.scrollTop = top - element.clientHeight / 2
    // Only a new reveal scrolls; rows change as folders open.
    // oxlint-disable-next-line react-hooks/exhaustive-deps
  }, [outliner.reveal])

  // Move the selection with the arrow keys and open folders with Enter.
  const selectedIndex = rows.findIndex((row) => pathOf(row) === props.selected)
  const onKey = (e: KeyboardEvent) => {
    // Step to the next or previous file row.
    const step = e.key === 'ArrowDown' ? 1 : e.key === 'ArrowUp' ? -1 : 0
    if (!step) return
    e.preventDefault()
    for (let i = selectedIndex + step; i >= 0 && i < rows.length; i += step) {
      const row = rows[i]!
      if (row.type === 'file') return props.onSelect(tree.paths[row.file]!)
    }
  }

  // Render the rows between the top and bottom of the box.
  const first = Math.max(0, Math.floor(scroll.top / rowHeight) - 4)
  const last = Math.min(
    rows.length,
    first + Math.ceil(scroll.height / rowHeight) + 8,
  )
  const searching = outliner.query.trim() !== ''
  return (
    <>
      <div className="count">
        {searching
          ? `${rows.length.toLocaleString()} matches`
          : `${tree.root.counts[outliner.filter].toLocaleString()} files`}
      </div>
      <div
        ref={box}
        className="rows"
        role="tree"
        aria-label="Archive"
        tabIndex={0}
        onKeyDown={onKey}
        onScroll={(e) =>
          setScroll({
            top: e.currentTarget.scrollTop,
            height: e.currentTarget.clientHeight,
          })
        }
      >
        <div style={{ height: rows.length * rowHeight }}>
          {rows.slice(first, last).map((row, i) => {
            // Place each row at its pitch and indent it by depth.
            const style = {
              top: (first + i) * rowHeight,
              paddingLeft: 8 + row.depth * 16,
            }
            const path = pathOf(row)
            if (row.type === 'dir')
              return (
                <DirRow
                  key={path}
                  row={row}
                  count={row.dir.counts[outliner.filter]}
                  style={style}
                  onToggle={() => dispatch({ type: 'toggle', path })}
                />
              )
            return (
              <FileRow
                key={path}
                path={path}
                name={searching ? path : tree.names[row.file]!}
                bytes={tree.sizes[row.file]!}
                selected={path === props.selected}
                style={style}
                onSelect={() => props.onSelect(path)}
              />
            )
          })}
        </div>
      </div>
    </>
  )
}

// DirRow shows a folder, whether it is open and how many files of the filter
// lie under it.
function DirRow(props: {
  row: Extract<Row, { type: 'dir' }>
  count: number
  style: CSSProperties
  onToggle: () => void
}) {
  const { row } = props
  return (
    <div
      className="row dir"
      role="treeitem"
      aria-expanded={row.open}
      style={props.style}
      onClick={props.onToggle}
    >
      <span className="twist" data-open={row.open}>
        <Icon name="chevron" />
      </span>
      <Icon name="folder" />
      <span className="name">{row.dir.name}</span>
      <span className="meta">{props.count.toLocaleString()}</span>
    </div>
  )
}

// FileRow shows a file by name, with its kind and size.
function FileRow(props: {
  path: string
  name: string
  bytes: number
  selected: boolean
  style: CSSProperties
  onSelect: () => void
}) {
  return (
    <div
      className="row file"
      role="treeitem"
      aria-selected={props.selected}
      style={props.style}
      title={props.path}
      onClick={props.onSelect}
    >
      <span className="twist" />
      <Icon name={kindOf(props.path)} />
      <span className="name">
        <bdi>{props.name}</bdi>
      </span>
      <span className="meta">{size(props.bytes)}</span>
    </div>
  )
}
