import { describe, it, expect } from 'vitest'
import { isFullHeight } from './imageDisplay'

describe('isFullHeight', () => {
  it('uses the site default when the event has no choice', () => {
    expect(isFullHeight('', true)).toBe(true)
    expect(isFullHeight(undefined, false)).toBe(false)
  })
  it('lets the event override the site default', () => {
    expect(isFullHeight('cropped', true)).toBe(false)
    expect(isFullHeight('full', false)).toBe(true)
  })
})
