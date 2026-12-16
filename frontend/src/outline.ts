import type { Row } from './client'

export const flatten = (rows: Row[]): Row[] => rows.flatMap((r) => [r, ...flatten(r.children)])
export function targets(rows: Row[], ids: string[], tasksOnly = false): Row[] {
  const selected = new Set(ids)
  const visit = (row: Row): Row[] =>
    selected.has(row.id) && (!tasksOnly || row.done !== undefined) ? [row] : row.children.flatMap(visit)
  return rows.flatMap(visit)
}
export function project(rows: Row[]) {
  const progress = new Map<string, { done: number; total: number }>()
  const completed: Row[] = []
  function count(row: Row) {
    const p = { done: 0, total: 0 }
    for (const child of row.children) {
      const childCount = count(child)
      p.done += childCount.done + Number(!!child.done)
      p.total += childCount.total + Number(child.done !== undefined)
    }
    progress.set(row.id, p)
    return p
  }
  function separate(row: Row): Row[] {
    const p = progress.get(row.id)!
    if (row.done && p.done === p.total) {
      completed.push(row)
      return []
    }
    return [{ ...row, children: row.children.flatMap(separate) }]
  }
  rows.forEach(count)
  return { main: rows.flatMap(separate), completed, progress }
}
export function visibleRows(rows: Row[], folded: string[]): Row[] {
  return rows.flatMap((row) => [
    row,
    ...(folded.includes(row.id) ? [] : visibleRows(row.children, folded)),
  ])
}
