import { describe, expect, test, vi } from 'vitest'
import type { BoardStore, MoveOutcome } from '../../store'
import type { Target } from '../../board/moveRules'
import { ticket } from './testing'
import { actionWords, createMoves, dropHint } from './useMoves'

const copy: Target = { column: 'planning', allowed: true, action: 'copy', resultColumn: 'done' }

describe('moving a cancelled ticket back to Planning', () => {
  test('the words say a copy is made and the ticket stays cancelled', () => {
    expect(actionWords(copy)).toBe('makes a copy in Planning')
    expect(dropHint(copy)).toBe('Drop to make a copy in Planning. This ticket stays cancelled.')
  })

  test('the announcement says copied, not moved to Done', () => {
    const t = ticket({ number: 7, column: 'done', resolution: 'cancelled' })
    const store = {
      state: { projects: new Map() },
      view: () => t,
      tasksOf: () => [],
      pending: new Map(),
      columns: { value: {} },
      requestMove: vi.fn(async (): Promise<MoveOutcome> => 'applied'),
      onEvent: () => () => undefined,
    } as unknown as BoardStore
    const polite = vi.fn()
    const moves = createMoves({ store, toast: { show: vi.fn() } as never, announcer: { polite, assertive: vi.fn() } as never, timers: { setTimeout: () => 0, clearTimeout: () => undefined } })
    moves.drop(7, copy, null)
    expect(polite).toHaveBeenCalledWith('#7 copied to Planning. It stays cancelled.')
  })
})
