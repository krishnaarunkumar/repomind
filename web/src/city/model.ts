import type { FolderLink } from '@/api/client';

/** What a building stands for: a folder, or a file when the city shows the inside of one. */
export interface Place {
  path: string;
  lines: number;
  /** Known users, when more of them exist than the links show. */
  users?: number;
}

/** How many others depend on this one, judged by confirmed links only. */
export type Demand = 'none' | 'few' | 'some' | 'many';

export const demands: Record<Demand, { label: string; colour: string }> = {
  many: { label: '6 or more', colour: '#ff9d80' },
  some: { label: '3 to 5', colour: '#ffd35c' },
  few: { label: '1 or 2', colour: '#6fd6ae' },
  none: { label: 'None found', colour: '#7cc4ff' },
};

export const colours = {
  selected: '#ff3d6e',
  usedBy: '#ff8a3d',
  uses: '#3f93ff',
  quiet: '#f3dfd6',
  /** By distance from the changed place. */
  hops: ['#ff3d6e', '#ff8a3d', '#ffb648', '#ffdc7a'],
};

/** A link is a guess when no import and no confirmed call supports it. */
export const isGuess = (link: FolderLink) => link.imports + link.confirmed_calls === 0;

const ending = (path: string, parts: number) => path.split('/').slice(-parts).join('/');

export const folderName = (path: string, repo: string) => ending(path, 1) || repo;

/** Names each folder by the shortest ending of its path that no other folder has, as in "printer/src". */
export function folderNames(paths: string[], repo: string): Map<string, string> {
  const names = new Map<string, string>();
  let open = paths;
  for (let parts = 1; open.length > 0; parts++) {
    const uses = new Map<string, number>();
    for (const path of paths) uses.set(ending(path, parts), (uses.get(ending(path, parts)) ?? 0) + 1);
    const done = (path: string) => uses.get(ending(path, parts)) === 1 || path.split('/').length <= parts;
    for (const path of open.filter(done)) names.set(path, ending(path, parts) || repo);
    open = open.filter((path) => !done(path));
  }
  return names;
}

export interface CityModel {
  places: Map<string, Place>;
  /** Every link that involves a place, by direction. */
  usedBy: Map<string, FolderLink[]>;
  uses: Map<string, FolderLink[]>;
  /** How many others use a place, without guesses. */
  users: Map<string, number>;
  demand: Map<string, Demand>;
}

export function buildModel(places: Place[], links: FolderLink[]): CityModel {
  const model: CityModel = { places: new Map(), usedBy: new Map(), uses: new Map(), users: new Map(), demand: new Map() };
  for (const place of places) {
    model.places.set(place.path, place);
    model.usedBy.set(place.path, []);
    model.uses.set(place.path, []);
  }
  for (const link of links) {
    model.uses.get(link.source)?.push(link);
    model.usedBy.get(link.target)?.push(link);
  }
  for (const { path, users: known } of places) {
    const users = known ?? model.usedBy.get(path)!.filter((link) => !isGuess(link)).length;
    model.users.set(path, users);
    model.demand.set(path, users > 5 ? 'many' : users > 2 ? 'some' : users > 0 ? 'few' : 'none');
  }
  return model;
}

/** The distance of every place that a change could reach, following links backwards. */
export function ripple(model: CityModel, start: string, guesses: boolean): Map<string, number> {
  const hops = new Map([[start, 0]]);
  const queue = [start];
  for (let at = queue.shift(); at !== undefined; at = queue.shift()) {
    for (const link of model.usedBy.get(at) ?? []) {
      if (hops.has(link.source) || (!guesses && isGuess(link))) continue;
      hops.set(link.source, hops.get(at)! + 1);
      queue.push(link.source);
    }
  }
  return hops;
}

export interface Plot {
  path: string;
  x: number;
  y: number;
  height: number;
}

const FLOOR = 22;

/**
 * Gives each place a square on the grid. The best connected go first and each
 * one takes the free square nearest to the places it is linked to, so related
 * buildings end up as neighbours. The result depends only on the data.
 */
export function plan(model: CityModel, shown: Place[]): { plots: Plot[]; size: number } {
  const size = Math.max(2, Math.ceil(Math.sqrt(shown.length * 1.15)));
  const tallest = Math.max(1, ...shown.map((place) => place.lines));
  const height = (place: Place) => FLOOR * Math.max(1, Math.round(7 * Math.sqrt(place.lines / tallest))) + 5; // Ends between two rows of windows.
  const near = new Map(shown.map(({ path }) => [path, new Map<string, number>()]));
  for (const { path } of shown) {
    for (const link of model.uses.get(path)!) {
      if (!near.has(link.target)) continue;
      const weight = isGuess(link) ? 0.2 : 1;
      near.get(path)!.set(link.target, weight);
      near.get(link.target)!.set(path, weight);
    }
  }
  const total = (path: string) => [...near.get(path)!.values()].reduce((sum, weight) => sum + weight, 0);
  const order = [...shown].sort((a, b) => total(b.path) - total(a.path) || a.path.localeCompare(b.path));
  const free: [number, number][] = [];
  for (let x = 0; x < size; x++) for (let y = 0; y < size; y++) free.push([x, y]);
  const placed = new Map<string, Plot>();
  const middle = (size - 1) / 2;
  for (const place of order) {
    const h = height(place);
    const cost = ([x, y]: [number, number]) => {
      // Tall buildings prefer the back, where they hide nothing.
      let sum = Math.hypot(x - middle, y - middle) * 0.35 + ((x + y) * h) / 260;
      for (const [path, weight] of near.get(place.path)!) {
        const other = placed.get(path);
        if (other) sum += weight * Math.hypot(x - other.x, y - other.y);
      }
      return sum;
    };
    let best = 0;
    for (let i = 1; i < free.length; i++) if (cost(free[i]) < cost(free[best])) best = i;
    const [[x, y]] = free.splice(best, 1);
    placed.set(place.path, { path: place.path, x, y, height: h });
  }
  return { plots: [...placed.values()].sort((a, b) => a.x + a.y - b.x - b.y || a.x - b.x), size };
}
