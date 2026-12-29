import { useCallback, useEffect, useState } from 'react'

function read(name: string): string | null {
  return typeof location === 'undefined' ? null : new URLSearchParams(location.search).get(name)
}

/** Every other parameter, and the hash, stay as they are. */
function write(name: string, value: string | null): void {
  if (typeof history === 'undefined') return
  const p = new URLSearchParams(location.search)
  if (value === null || value === '') p.delete(name)
  else p.set(name, value)
  const query = p.toString()
  const next = `${location.pathname}${query ? `?${query}` : ''}${location.hash}`
  if (next === `${location.pathname}${location.search}${location.hash}`) return
  try {
    history.replaceState(history.state, '', next)
  } catch {
    // Safari refuses more than 100 changes in 30 seconds. The page has the value; the address catches up with the next one.
  }
}

/**
 * A filter, sort or search kept in the page's address, so the view can be
 * reloaded, bookmarked or sent to someone. Used like `useState`.
 *
 * - The address is REPLACED, not pushed: Back leaves the page. It does not
 *   walk through every letter of a search.
 * - The usual value is not written, so a page left as it opens has a plain
 *   address. Setting null goes back to it.
 * - An address is something people type and old links carry. A value that is
 *   not in `allowed` reads as the usual one, rather than as an empty page.
 */
export function useAddressState<T extends string>(name: string, usual: T, allowed?: readonly T[]): [T, (next: T | null) => void] {
  const [raw, setRaw] = useState(() => read(name))
  useEffect(() => {
    const onPop = () => setRaw(read(name))
    window.addEventListener('popstate', onPop)
    return () => window.removeEventListener('popstate', onPop)
  }, [name])
  const set = useCallback((next: T | null) => {
    const kept = next === usual ? null : next
    setRaw(kept)
    write(name, kept)
  }, [name, usual])
  const known = raw !== null && (!allowed || (allowed as readonly string[]).includes(raw))
  return [known ? (raw as T) : usual, set]
}
