import { useEffect, useRef } from 'react';

interface Spring {
  value: number;
  speed: number;
  goal: number;
  wait: number;
}

export const prefersStill = () => window.matchMedia('(prefers-reduced-motion: reduce)').matches;

/**
 * Moves named values towards their goals with a little bounce. Values go
 * straight to the page through `apply`, without rendering React each frame.
 */
export function useSprings(goals: Map<string, number>, apply: (name: string, value: number) => void) {
  const springs = useRef(new Map<string, Spring>());
  const frame = useRef(0);
  const latest = useRef(apply);
  latest.current = apply;

  const run = useRef(() => {
    cancelAnimationFrame(frame.current);
    let last = performance.now();
    const tick = (now: number) => {
      const step = Math.min(0.032, (now - last) / 1000);
      last = now;
      let moving = false;
      for (const [name, spring] of springs.current) {
        if (spring.wait > 0) {
          spring.wait -= step;
          moving = true;
          continue;
        }
        const pull = (spring.goal - spring.value) * 150 - spring.speed * 14;
        spring.speed += pull * step;
        spring.value += spring.speed * step;
        if (Math.abs(spring.speed) < 0.4 && Math.abs(spring.goal - spring.value) < 0.2) {
          spring.value = spring.goal;
          spring.speed = 0;
        } else moving = true;
        latest.current(name, Math.max(2, spring.value));
      }
      if (moving) frame.current = requestAnimationFrame(tick);
    };
    frame.current = requestAnimationFrame(tick);
  });

  useEffect(() => {
    const still = prefersStill();
    let index = 0;
    for (const [name, goal] of goals) {
      const known = springs.current.get(name);
      const spring = known ?? { value: 2, speed: 0, goal, wait: index++ * 0.035 };
      spring.goal = goal;
      if (still) Object.assign(spring, { value: goal, speed: 0, wait: 0 });
      springs.current.set(name, spring);
      latest.current(name, spring.value);
    }
    for (const name of springs.current.keys()) if (!goals.has(name)) springs.current.delete(name);
    if (!still) run.current();
  }, [goals]);

  useEffect(() => () => cancelAnimationFrame(frame.current), []);

  /** Throws values upwards; they fall back by themselves. */
  return (names: Iterable<string>, speed = 420) => {
    if (prefersStill()) return;
    for (const name of names) {
      const spring = springs.current.get(name);
      if (spring) spring.speed += speed;
    }
    run.current();
  };
}
