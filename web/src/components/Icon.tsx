import type { ReactNode, SVGProps } from 'react';

export type IconName =
  | 'repos'
  | 'search'
  | 'graph'
  | 'impact'
  | 'plus'
  | 'refresh'
  | 'trash'
  | 'arrowRight'
  | 'arrowUpRight'
  | 'alert'
  | 'check'
  | 'branch'
  | 'code'
  | 'close'
  | 'play'
  | 'external'
  | 'chevronDown'
  | 'layers'
  | 'spark'
  | 'info'
  | 'focus';

interface IconProps extends SVGProps<SVGSVGElement> {
  name: IconName;
  size?: number;
}

const paths: Record<IconName, ReactNode> = {
  repos: (
    <>
      <path d="M4 5.5A2.5 2.5 0 0 1 6.5 3H20v15H6.5A2.5 2.5 0 0 0 4 20.5z" />
      <path d="M4 20.5A2.5 2.5 0 0 1 6.5 18H20v3H6.5A2.5 2.5 0 0 1 4 20.5z" />
      <path d="M9 7.5h6" />
    </>
  ),
  search: (
    <>
      <circle cx="10.8" cy="10.8" r="6.3" />
      <path d="m15.5 15.5 4.2 4.2" />
    </>
  ),
  graph: (
    <>
      <circle cx="5.5" cy="6" r="2.2" />
      <circle cx="18" cy="5.5" r="2.2" />
      <circle cx="12" cy="18.5" r="2.2" />
      <path d="m7 7.4 3.6 8.8M15.9 6.8l-2.7 9.3M7.7 6h8.1" />
    </>
  ),
  impact: (
    <>
      <circle cx="12" cy="12" r="8.3" />
      <circle cx="12" cy="12" r="4.1" />
      <circle cx="12" cy="12" r="0.8" fill="currentColor" />
      <path d="M12 1.8v3M12 19.2v3M1.8 12h3M19.2 12h3" />
    </>
  ),
  plus: <path d="M12 5v14M5 12h14" />,
  refresh: (
    <>
      <path d="M20 7.5V3.8l-2.6 2.6A8.2 8.2 0 1 0 20.2 14" />
      <path d="M20 3.8h-3.8" />
    </>
  ),
  trash: (
    <>
      <path d="M4 7h16M9.5 7V4.5h5V7M6.5 7l.9 12.2a1.8 1.8 0 0 0 1.8 1.6h5.6a1.8 1.8 0 0 0 1.8-1.6L17.5 7" />
      <path d="M10 11v5M14 11v5" />
    </>
  ),
  arrowRight: <path d="M4 12h16M14 6l6 6-6 6" />,
  arrowUpRight: <path d="M6 18 18 6M9 6h9v9" />,
  alert: (
    <>
      <path d="M12 3.5 21.2 19.5H2.8z" />
      <path d="M12 9v4.7M12 16.7v.1" />
    </>
  ),
  check: <path d="m4.5 12.5 5 5L19.5 6.8" />,
  branch: (
    <>
      <circle cx="6" cy="5" r="2" />
      <circle cx="6" cy="19" r="2" />
      <circle cx="18" cy="8" r="2" />
      <path d="M6 7v10M18 10c0 4-5 2.5-9.5 6.5" />
    </>
  ),
  code: <path d="m8.5 7-5 5 5 5M15.5 7l5 5-5 5M13.5 4.5l-3 15" />,
  close: <path d="M6 6l12 12M18 6 6 18" />,
  play: <path d="M8 5.5v13l10.5-6.5z" />,
  external: (
    <>
      <path d="M13.5 5H5v14h14v-8.5" />
      <path d="M11 13 20 4M14.5 4H20v5.5" />
    </>
  ),
  chevronDown: <path d="m6 9 6 6 6-6" />,
  layers: (
    <>
      <path d="m12 3 9 5-9 5-9-5z" />
      <path d="m3.5 12.5 8.5 4.7 8.5-4.7M3.5 16.5 12 21.2l8.5-4.7" />
    </>
  ),
  spark: (
    <>
      <path d="M12 2.8c.7 5.5 3.7 8.5 9.2 9.2-5.5.7-8.5 3.7-9.2 9.2-.7-5.5-3.7-8.5-9.2-9.2 5.5-.7 8.5-3.7 9.2-9.2z" />
    </>
  ),
  info: (
    <>
      <circle cx="12" cy="12" r="8.5" />
      <path d="M12 11v5M12 7.8v.1" />
    </>
  ),
  focus: (
    <>
      <path d="M4 8V4h4M20 8V4h-4M4 16v4h4M20 16v4h-4" />
      <circle cx="12" cy="12" r="2.5" />
    </>
  ),
};

export function Icon({ name, size = 18, ...rest }: IconProps) {
  return (
    <svg
      aria-hidden="true"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.8}
      strokeLinecap="round"
      strokeLinejoin="round"
      {...rest}
    >
      {paths[name]}
    </svg>
  );
}

export function BrandMark({ size = 38 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 44 44" role="img" aria-label="RepoMind mark">
      <rect x="1" y="1" width="42" height="42" rx="12" fill="#e45b2d" />
      <path d="M12 28.5 20.5 13l11 15.5" stroke="#f8f4ea" strokeWidth="2.6" strokeLinecap="round" fill="none" />
      <path d="M20.5 13v14.5" stroke="#f8f4ea" strokeWidth="1.3" strokeDasharray="2.5 3" opacity="0.75" />
      <circle cx="12" cy="28.5" r="4" fill="#142024" stroke="#f8f4ea" strokeWidth="2.2" />
      <circle cx="20.5" cy="13" r="3.5" fill="#f0bd4c" stroke="#142024" strokeWidth="2" />
      <circle cx="31.5" cy="28.5" r="4" fill="#155e63" stroke="#f8f4ea" strokeWidth="2.2" />
    </svg>
  );
}
