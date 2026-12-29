import { useEffect, useState } from 'react'

/** How long a window has to be in front before a click in it is taken as meant for it. */
const settleTime = 1000

/**
 * True once the window has had the focus for a second. Another website can put a window over this one and close it
 * between the two clicks of a double click, so that the second click lands on a button that the person never saw.
 */
export function useSettledFocus(): boolean {
  const [settled, setSettled] = useState(false)
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined
    const restart = () => {
      clearTimeout(timer)
      setSettled(false)
      if (document.hasFocus()) timer = setTimeout(() => setSettled(true), settleTime)
    }
    restart()
    window.addEventListener('focus', restart)
    window.addEventListener('blur', restart)
    return () => {
      clearTimeout(timer)
      window.removeEventListener('focus', restart)
      window.removeEventListener('blur', restart)
    }
  }, [])
  return settled
}
