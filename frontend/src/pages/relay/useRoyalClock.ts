import { useEffect, useState } from 'react';

export function clockOffset(serverTime?: number) {
  return serverTime ? serverTime - Date.now() : 0;
}

// Only a visible countdown ticks every second. Reports wake once, on expiry.
export function useRoyalClock(deadline: number, countdown = false) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!Number.isFinite(deadline)) return;
    let timer: number | undefined;
    function tick() {
      window.clearTimeout(timer);
      if (document.hidden) return;
      const time = Date.now();
      setNow(time);
      const left = deadline - time;
      if (left > 0) timer = window.setTimeout(tick, countdown ? left % 1000 || 1000 : left);
    }
    tick();
    document.addEventListener('visibilitychange', tick);
    return () => {
      window.clearTimeout(timer);
      document.removeEventListener('visibilitychange', tick);
    };
  }, [deadline, countdown]);
  return now;
}
