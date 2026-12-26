import { memo, useMemo, useRef } from 'react';
import type { FolderLink } from '@/api/client';
import { prefersStill, useSprings } from './useSprings';
import type { Plot } from './model';

const CELL_W = 84;
const CELL_H = 46;
const HALF_W = 56;
const HALF_H = 31;
const SLOPE = HALF_H / HALF_W;

export interface Paint {
  roof: string;
  walls?: string;
  /** Sunk buildings are out of the way and have quiet labels. */
  sunk: boolean;
}

export interface Arc {
  link: FolderLink;
  /** A change travels from one end to the other. */
  from: string;
  to: string;
  colour: string;
  guess: boolean;
}

interface Props {
  plots: Plot[];
  size: number;
  name: (path: string) => string;
  describe: (path: string) => string;
  paint: (path: string) => Paint;
  arcs: Arc[];
  hasLabel: (path: string) => boolean;
  selected?: string;
  openLink?: string;
  /** The ground differs, so that it is clear whether this is the city or the inside of a building. */
  inside: boolean;
  label: string;
  onSelect: (path?: string) => void;
  onEnter?: (path: string) => void;
  onHover: (path?: string) => void;
  onOpenLink: (link: FolderLink) => void;
  /** Receives a function that makes buildings jump. */
  jumpRef: { current: ((paths: Iterable<string>) => void) | null };
}

export const linkKey = (link: FolderLink) => `${link.source}\n${link.target}`;

const short = (label: string) => (label.length > 16 ? `${label.slice(0, 15)}…` : label);

const at = (x: number, y: number): [number, number] => [(x - y) * CELL_W, (x + y) * CELL_H];

function Tree({ x, y, scale = 1 }: { x: number; y: number; scale?: number }) {
  return (
    <g transform={`translate(${x} ${y}) scale(${scale})`}>
      <ellipse cy="2" rx="15" ry="7" fill="#c97d63" opacity="0.35" />
      <path d="M-2.5 0V-12H2.5V0z" fill="#a3654c" />
      <circle cy="-23" r="15" fill="#4fbf8f" />
      <circle cx="-4" cy="-27" r="8" fill="#83dcb1" />
    </g>
  );
}

const Ground = memo(function Ground({ size, plots, inside }: { size: number; plots: Plot[]; inside: boolean }) {
  const edge = 0.68;
  const [floor, left, right] = inside ? ['#fff3d1', '#e8c777', '#cfa955'] : ['#ffcdb1', '#dd8f75', '#c97b62'];
  const [n, e, s, w] = [at(-edge, -edge), at(size - 1 + edge, -edge), at(size - 1 + edge, size - 1 + edge), at(-edge, size - 1 + edge)];
  const taken = new Set(plots.map((plot) => `${plot.x},${plot.y}`));
  const parks: [number, number][] = [];
  for (let x = 0; x < size; x++) for (let y = 0; y < size; y++) if (!taken.has(`${x},${y}`)) parks.push([x, y]);
  const streets = Array.from({ length: size - 1 }, (_, i) => i + 0.5);
  return (
    <g>
      <path d={`M${w}L${s}v26L${w[0]} ${w[1] + 26}z`} fill={left} />
      <path d={`M${s}L${e}v26L${s[0]} ${s[1] + 26}z`} fill={right} />
      <path d={`M${n}L${e}L${s}L${w}z`} fill={floor} />
      <g stroke="#fff" strokeWidth="9" opacity="0.7">
        {streets.map((i) => (
          <path key={i} d={`M${at(i, -edge)}L${at(i, size - 1 + edge)}M${at(-edge, i)}L${at(size - 1 + edge, i)}`} />
        ))}
      </g>
      {parks.map(([px, py]) => {
        const [x, y] = at(px, py);
        return (
          <g key={`${px},${py}`}>
            <path d={`M${x - HALF_W} ${y}L${x} ${y - HALF_H}L${x + HALF_W} ${y}L${x} ${y + HALF_H}z`} fill="#a9e3bd" />
            <Tree x={x - 20} y={y - 1} scale={0.9} />
            <Tree x={x + 18} y={y + 6} />
          </g>
        );
      })}
    </g>
  );
});

function arcPath(from: Plot, to: Plot): string {
  const [ax, ay] = at(from.x, from.y);
  const [bx, by] = at(to.x, to.y);
  const [y1, y2] = [ay - from.height - 4, by - to.height - 4];
  const lift = 50 + Math.hypot(bx - ax, y2 - y1) * 0.32;
  // Buildings straight behind each other need an arc that bends sideways.
  const bend = Math.abs(bx - ax) < CELL_W ? 95 : 0;
  return `M${ax} ${y1}Q${(ax + bx) / 2 + bend} ${Math.min(y1, y2) - lift} ${bx} ${y2}`;
}

export function CityScene(props: Props) {
  const { plots, size, paint, arcs, selected, openLink } = props;
  const parts = useRef(new Map<string, { body?: SVGGElement | null; label?: SVGGElement | null; height?: number }>());
  const part = (path: string) => {
    if (!parts.current.has(path)) parts.current.set(path, {});
    return parts.current.get(path)!;
  };
  const byPath = useMemo(() => new Map(plots.map((plot) => [plot.path, plot])), [plots]);

  const goalKey = plots.map((plot) => (paint(plot.path).sunk ? 0 : 1)).join('');
  const goals = useMemo(
    () => new Map(plots.map((plot, i) => [plot.path, goalKey[i] === '0' ? 5 : plot.height])),
    [plots, goalKey],
  );
  const jump = useSprings(goals, (path, height) => {
    const { body, label } = part(path);
    body?.setAttribute('transform', `translate(0 ${-height})`);
    body?.querySelectorAll('rect').forEach((rect) => rect.setAttribute('height', String(height)));
    label?.setAttribute('transform', `translate(0 ${-height})`);
    part(path).height = height;
  });
  props.jumpRef.current = jump;

  const top = Math.min(0, ...plots.map((plot) => at(plot.x, plot.y)[1] - plot.height)) - 120;
  const bottom = at(size - 1, size - 1)[1] + 110;
  const side = size * CELL_W + 50;
  const still = prefersStill();

  return (
    <svg
      viewBox={`${-side} ${top} ${side * 2} ${bottom - top}`}
      className="block size-full select-none"
      role="group"
      aria-label={props.label}
      onClick={() => props.onSelect(undefined)}
    >
      <defs>
        <pattern id="windows" width="18.66" height="22" patternUnits="userSpaceOnUse">
          <rect x="5" y="7" width="9" height="10" rx="1" fill="#fff" />
        </pattern>
      </defs>
      <Ground size={size} plots={plots} inside={props.inside} />
      {plots.map((plot) => {
        const [x, y] = at(plot.x, plot.y);
        const { roof, walls = roof, sunk } = paint(plot.path);
        return (
          <g
            key={plot.path}
            transform={`translate(${x} ${y})`}
            className="city-building"
            role="button"
            tabIndex={0}
            aria-pressed={plot.path === selected}
            aria-label={props.describe(plot.path)}
            data-place={plot.path}
            onDoubleClick={() => props.onEnter?.(plot.path)}
            onClick={(event) => {
              event.stopPropagation();
              props.onSelect(plot.path === selected ? undefined : plot.path);
            }}
            onKeyDown={(event) => {
              if (event.key !== 'Enter' && event.key !== ' ') return;
              event.preventDefault();
              props.onSelect(plot.path);
            }}
            onPointerEnter={() => props.onHover(plot.path)}
            onPointerLeave={() => props.onHover(undefined)}
            onFocus={() => props.onHover(plot.path)}
            onBlur={() => props.onHover(undefined)}
          >
            <path d={`M${-HALF_W} 0L0 ${HALF_H}L${HALF_W + 26} ${-14}L26 ${-14 - HALF_H}z`} fill="#b8674c" opacity="0.18" />
            {plot.path === selected && !still && <ellipse className="city-ring" rx={HALF_W} ry={HALF_H} fill="none" stroke="#ff3d6e" strokeWidth="5" />}
            <g ref={(node) => void (part(plot.path).body = node)}>
              <g transform={`matrix(1 ${SLOPE} 0 1 ${-HALF_W} 0)`}>
                <rect width={HALF_W} className="city-paint" style={{ fill: walls }} />
                <rect width={HALF_W} fill="#2a2347" opacity="0.1" />
                {!sunk && <rect width={HALF_W} fill="url(#windows)" opacity="0.75" />}
              </g>
              <g transform={`matrix(1 ${-SLOPE} 0 1 0 ${HALF_H})`}>
                <rect width={HALF_W} className="city-paint" style={{ fill: walls }} />
                <rect width={HALF_W} fill="#2a2347" opacity="0.26" />
                {!sunk && <rect width={HALF_W} fill="url(#windows)" opacity="0.42" />}
              </g>
              <path className="city-paint city-roof" d={`M${-HALF_W} 0L0 ${-HALF_H}L${HALF_W} 0L0 ${HALF_H}z`} style={{ fill: roof }} />
              {sunk && (
                <text y={5} textAnchor="middle" fontSize="14" fontWeight="600" fill="#2a2347" opacity="0.6" aria-hidden>{short(props.name(plot.path))}</text>
              )}
              {!sunk && <path d={`M${-HALF_W + 14} 0L0 ${-HALF_H + 8}L${HALF_W - 14} 0L0 ${HALF_H - 8}z`} fill="#fff" opacity="0.22" />}
            </g>
          </g>
        );
      })}
      <g fill="none" strokeLinecap="round">
        {arcs.map((arc) => {
          const from = byPath.get(arc.from);
          const to = byPath.get(arc.to);
          if (!from || !to) return null;
          const d = arcPath(from, to);
          const { imports, confirmed_calls, probable_calls } = arc.link;
          const width = 3 + Math.min(4, Math.log2(imports + confirmed_calls + probable_calls));
          const open = linkKey(arc.link) === openLink;
          return (
            <g
              key={`${arc.from}\n${arc.to}`}
              className="city-arc"
              onClick={(event) => {
                event.stopPropagation();
                props.onOpenLink(arc.link);
              }}
            >
              <title>{`${props.name(arc.link.source)} uses ${props.name(arc.link.target)}${arc.guess ? ' (a guess)' : ''}. Click for evidence.`}</title>
              <path d={d} stroke="#fff" strokeWidth={width + (open ? 9 : 5)} opacity="0.9" className={arc.guess ? 'city-fade' : 'city-draw'} pathLength={1} />
              <path
                d={d}
                stroke={arc.colour}
                strokeWidth={width + (open ? 2 : 0)}
                pathLength={arc.guess ? undefined : 1}
                strokeDasharray={arc.guess ? '3 11' : undefined}
                className={arc.guess ? 'city-fade' : 'city-draw'}
              />
              <path d={d} stroke="transparent" strokeWidth="24" />
              {still ? (
                <circle cx={at(to.x, to.y)[0]} cy={at(to.x, to.y)[1] - to.height - 4} r="8" fill={arc.colour} stroke="#fff" strokeWidth="3" />
              ) : (
                [0, 0.9].map((begin) => (
                  <circle key={begin} r="6.5" fill={arc.colour} stroke="#fff" strokeWidth="2.5" className="city-late">
                    <animateMotion dur="1.8s" begin={`${-begin}s`} repeatCount="indefinite" path={d} />
                  </circle>
                ))
              )}
            </g>
          );
        })}
      </g>
      <g className="pointer-events-none" textAnchor="middle" fontWeight="700" aria-hidden>
        {plots.map((plot) => {
          const [x, y] = at(plot.x, plot.y);
          if (paint(plot.path).sunk || !props.hasLabel(plot.path)) return null;
          const label = short(props.name(plot.path));
          const main = plot.path === selected;
          return (
            <g key={plot.path} transform={`translate(${x} ${y})`}>
              <g
                ref={(node) => {
                  const own = part(plot.path);
                  own.label = node;
                  node?.setAttribute('transform', `translate(0 ${-(own.height ?? 0)})`);
                }}
              >
                {main && <rect x={-label.length * 5.6 - 14} y={-17} width={label.length * 11.2 + 28} height="33" rx="16.5" fill="#2a2347" />}
                <text
                  y={6}
                  fontSize={main ? 19 : 17}
                  fill={main ? '#fff' : '#2a2347'}
                  stroke={main ? 'none' : '#fff'}
                  strokeWidth="5"
                  strokeOpacity="0.8"
                  strokeLinejoin="round"
                  paintOrder="stroke"
                >
                  {label}
                </text>
              </g>
            </g>
          );
        })}
      </g>
    </svg>
  );
}
