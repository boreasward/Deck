const paths = {
  today:
    'M5 5h14q2 0 2 2v12q0 2-2 2H5q-2 0-2-2V7q0-2 2-2ZM7 3v4m10-4v4M3 10h18M8.7 15.5l2.1 2.1 4.4-4.4',
  agents:
    'M7 8h10q4 0 4 4v4q0 4-4 4H7q-4 0-4-4v-4q0-4 4-4ZM12 8V4m-1.5 0a1.5 1.5 0 1 0 3 0 1.5 1.5 0 1 0-3 0ZM8.5 13v2m7-2v2M1 13v2m22-2v2',
  settings:
    'M9 4l.7-2h4.6l.7 2 2.4 1.4 2-.4 2.3 4-1.5 1.5v3l1.5 1.5-2.3 4-2-.4L15 20l-.7 2H9.7L9 20l-2.4-1.4-2 .4-2.3-4 1.5-1.5v-3L2.3 9l2.3-4 2 .4ZM8.5 12a3.5 3.5 0 1 0 7 0 3.5 3.5 0 1 0-7 0Z',
  add: 'M12 5v14M5 12h14',
  enter: 'M20 6v8H4m5-5-5 5 5 5',
  folder: 'M3 7q0-2 2-2h5l2 2h7q2 0 2 2v8q0 2-2 2H5q-2 0-2-2ZM3 10h18',
  down: 'm6 9 6 6 6-6',
  right: 'm9 6 6 6-6 6',
  check: 'm5 12 4.2 4.2L19 6.8',
  clear: 'M4 6h16M9 6V3h6v3M6 6l1 14h10l1-14M10 10v6m4-6v6',
  history: 'M3 11a9 9 0 1 1 2 7M3 5v6h6m3-4v5l3 2',
  archive: 'M3 4h18v5H3ZM5 9v11h14V9m-9 4h4',
  copy: 'M9 9h12v12H9ZM15 6V3H3v12h3',
  moon: 'M21 14a9 9 0 0 1-11-11 9.3 9.3 0 1 0 11 11Z',
  sun: 'M7 12a5 5 0 1 0 10 0 5 5 0 1 0-10 0ZM12 2v2m0 16v2M2 12h2m16 0h2M5 5l1 1m12 12 1 1M5 19l1-1M18 6l1-1',
  demo: 'M4 5h16v12H4ZM9 21h6m-3 0v-4m-2-9 5 3-5 3Z',
  close: 'm6 6 12 12M6 18 18 6',
  reset: 'M4 11a8 8 0 1 1 1 6M4 5v6h6',
  terminal: 'M3 5h18v14H3Zm4 4 3 3-3 3m6 0h4',
  stack: 'm3 7 9-4 9 4-9 4ZM3 12l9 4 9-4M3 17l9 4 9-4',
  keys: 'M2 5h20v14H2ZM6 9h.2m3.8 0h.2m3.8 0h.2m3.8 0h.2M6 12h.2m3.8 0h.2m3.8 0h.2m3.8 0h.2M8 15h8',
  warn: 'M12 4 2 20h20ZM12 10v4m0 3v.1',
}
export function Icon({ name, size = 18 }: { name: keyof typeof paths; size?: number }) {
  return (
    <svg
      aria-hidden="true"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.7"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d={paths[name]} />
    </svg>
  )
}
export function Logo() {
  return (
    <svg aria-hidden="true" width="32" height="32" viewBox="0 0 32 32" fill="none">
      <g transform="rotate(-11 16 16)">
        <rect x="2" y="3" width="22" height="24" rx="6" fill="var(--pale)" />
        <rect
          x="6"
          y="6"
          width="22"
          height="24"
          rx="6"
          fill="var(--primary)"
          stroke="var(--rail)"
          strokeWidth="1.7"
        />
        <path d="M12 13h10m-10 5h7m-7 5h4" stroke="var(--on)" strokeWidth="2.2" strokeLinecap="round" />
      </g>
    </svg>
  )
}
