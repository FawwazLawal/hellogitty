import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, renderHook } from '@testing-library/react'
import { useAddressState } from './useAddressState'

const at = (path: string) => history.replaceState(null, '', path)
const now = () => location.pathname + location.search + location.hash
afterEach(() => { vi.restoreAllMocks(); at('/') })

const SORTS = ['name', 'open'] as const
const sort = () => renderHook(() => useAddressState<(typeof SORTS)[number]>('sort', 'name', SORTS))

describe('useAddressState', () => {
  it('starts from the address, and writes only what is not the usual value', () => {
    at('/repos?sort=open')
    const { result } = sort()
    expect(result.current[0]).toBe('open')
    act(() => result.current[1]('name'))
    expect(result.current[0]).toBe('name')
    expect(now()).toBe('/repos')
    act(() => result.current[1]('open'))
    expect(now()).toBe('/repos?sort=open')
    act(() => result.current[1](null))
    expect([result.current[0], now()]).toEqual(['name', '/repos'])
  })

  it('leaves the other parameters and the hash alone', () => {
    at('/repos?q=a%26b&x=1#list')
    const { result } = sort()
    act(() => result.current[1]('open'))
    expect(now()).toBe('/repos?q=a%26b&x=1&sort=open#list')
  })

  it('a value it does not know reads as the usual one', () => {
    at('/repos?sort=toString')
    expect(sort().result.current[0]).toBe('name')
  })

  it('any words are a search, and come back as they were typed', () => {
    const { result } = renderHook(() => useAddressState<string>('q', ''))
    act(() => result.current[1]('c++ & #12'))
    expect(new URLSearchParams(location.search).get('q')).toBe('c++ & #12')
    expect(renderHook(() => useAddressState<string>('q', '')).result.current[0]).toBe('c++ & #12')
    act(() => result.current[1](''))
    expect(now()).toBe('/')
  })

  it('adds nothing to the history, and follows it', () => {
    const push = vi.spyOn(history, 'pushState')
    const { result } = sort()
    act(() => result.current[1]('open'))
    expect(push).not.toHaveBeenCalled()
    act(() => { at('/'); window.dispatchEvent(new PopStateEvent('popstate')) })
    expect(result.current[0]).toBe('name')
  })

  it('keeps the value when the browser refuses to change the address', () => {
    vi.spyOn(history, 'replaceState').mockImplementation(() => { throw new Error('SecurityError') })
    const { result } = sort()
    act(() => result.current[1]('open'))
    expect(result.current[0]).toBe('open')
  })
})
