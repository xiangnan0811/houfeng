import { cx } from './tone'
const paths = {
  home: 'M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z',
  menu: 'M3 5h18M3 12h18M3 19h18', panel: 'M4 4h16q1 0 1 1v14q0 1-1 1H4q-1 0-1-1V5q0-1 1-1ZM9 4v16',
  search: 'M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0ZM15 15l6 6',
  right: 'm9 5 7 7-7 7', left: 'm15 5-7 7 7 7', down: 'm5 9 7 7 7-7', up: 'm5 15 7-7 7 7',
  arrowRight: 'M4 12h16m-7-7 7 7-7 7', arrowLeft: 'M20 12H4m7-7-7 7 7 7', arrowUp: 'M12 21V3m-7 7 7-7 7 7', arrowDown: 'M12 3v18m-7-7 7 7 7-7', external: 'M14 4h6v6M20 4l-9 9M18 14v5q0 1-1 1H5q-1 0-1-1V7q0-1 1-1h5',
  activity: 'M2 12h5l3-9 4 18 3-9h5', server: 'M4 3h16q2 0 2 2v3q0 2-2 2H4q-2 0-2-2V5q0-2 2-2ZM4 14h16q2 0 2 2v3q0 2-2 2H4q-2 0-2-2v-3q0-2 2-2ZM6 6.5h1M6 17.5h1',
  clock: 'M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0ZM12 6v6l4 2', history: 'M3 4v5h5M3.5 9A9.5 9.5 0 1 1 3 14M12 7.5V12l3.5 2',
  alert: 'M10.4 4a1.8 1.8 0 0 1 3.2 0l8 14q1.3 2.5-1.6 2.5H4q-2.9 0-1.6-2.5ZM12 9v4m0 3.5v.1', critical: 'M8 2h8l6 6v8l-6 6H8l-6-6V8zM12 7v6m0 4v.1',
  calendar: 'M4 5h16q1 0 1 1v14q0 1-1 1H4q-1 0-1-1V6q0-1 1-1ZM7 3v4m10-4v4M3 10h18', card: 'M4 5h16q2 0 2 2v10q0 2-2 2H4q-2 0-2-2V7q0-2 2-2ZM2 10h20M6 15h4',
  more: 'M5 12h.1M12 12h.1M19 12h.1', filter: 'M3 6h5m4 0h9M3 18h9m4 0h5M10 4a2 2 0 1 0 .01 0M14 16a2 2 0 1 0 .01 0',
  check: 'm4 12 5 5L20 6', x: 'M6 6l12 12M6 18 18 6', plus: 'M12 5v14M5 12h14', minus: 'M5 12h14',
  cpu: 'M5 5h14v14H5zM9 9h6v6H9zM9 2v3m6-3v3M9 19v3m6-3v3M2 9h3m-3 6h3m14-6h3m-3 6h3', memory: 'M2 6h20v11H2zM6 10v3m4-3v3m4-3v3m4-3v3M5 17v2m5-2v2m5-2v2m4-2v2', disk: 'M2 14 6 4h12l4 10v6H2zM2 14h20M6 17h1m3 0h1',
  network: 'M9 3h6v6H9zM3 16h6v5H3zm12 0h6v5h-6zM6 16v-4h12v4m-6-4V9', target: 'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0ZM15.5 12a3.5 3.5 0 1 1-7 0 3.5 3.5 0 1 1 7 0ZM12 1v4m0 14v4M1 12h4m14 0h4',
  refresh: 'M20 10a8 8 0 0 0-14-4L3 9m0-6v6h6m-5 5a8 8 0 0 0 14 4l3-3m0 6v-6h-6', info: 'M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0ZM12 11v6m0-10v.1', chart: 'M3 3v18h18M7 15l5-6 4 3 5-8', scale: 'M12 3v18M7 21h10M4 7h16M4 7l-3 7a3.4 3.4 0 0 0 6 0ZM20 7l-3 7a3.4 3.4 0 0 0 6 0Z',
  bell: 'M3 17h18l-2-4V9a7 7 0 1 0-14 0v4zM10 20q2 3 4 0', expand: 'M3 9V3h6m6 0h6v6M3 15v6h6m6 0h6v-6', wrench: 'M21 7l-5 5-4-4 5-5a6.5 6.5 0 0 0-8 8L3 17a3 3 0 0 0 4 4l6-6a6.5 6.5 0 0 0 8-8Z',
  ok: 'M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0ZM7.5 12l3 3 6-6', pause: 'M8 5v14M16 5v14', play: 'M7 4l12 8-12 8z', unlink: 'M10 14a4 4 0 0 1 0-5l1-1M14 10a4 4 0 0 1 0 5l-1 1M7 8 5 10a4 4 0 0 0 5 6M17 16l2-2a4 4 0 0 0-5-6M4 3l2 2M20 21l-2-2', link: 'M10 14a4 4 0 0 1 0-5.500l3-3a4 4 0 0 1 5.500 5.500l-1.500 1.500M14 10a4 4 0 0 1 0 5.500l-3 3A4 4 0 0 1 5.500 13L7 11.500',
  cloud: 'M7 19a5 5 0 1 1 0-10A7 7 0 0 1 20 11a4 4 0 0 1-1 8H7Z', archive: 'M2 4h20v5H2zM4 9v11h16V9M9 13h6', book: 'M5 3h15v18H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2ZM3 18h17M8 7h8m-8 4h5', terminal: 'M3 4h18v16H3zM7 8l4 4-4 4m6 0h4',
  settings: 'M3 7h9m4 0h5M3 17h4m4 0h10M12 7a2 2 0 1 0 4 0 2 2 0 1 0-4 0M7 17a2 2 0 1 0 4 0 2 2 0 1 0-4 0', edit: 'M4 20h4L20 8l-4-4L4 16zM14 6l4 4', trash: 'M4 7h16M9 7V4h6v3M6 7l1 14h10l1-14M10 11v6m4-6v6', upload: 'M12 16V4m-5 5 5-5 5 5M4 16v4h16v-4', download: 'M12 4v12m-5-5 5 5 5-5M4 16v4h16v-4', copy: 'M8 8h12v12H8zM16 8V4H4v12h4', user: 'M16 8a4 4 0 1 1-8 0 4 4 0 1 1 8 0ZM4 21c0-9 16-9 16 0', lock: 'M5 11h14v10H5zM8 11V7a4 4 0 0 1 8 0v4', shield: 'M12 2l8 3v6c0 6-4 9-8 11-4-2-8-5-8-11V5z', key: 'M13 10a5 5 0 1 1-10 0 5 5 0 1 1 10 0ZM12 13l9 8M17 17l2-2', globe: 'M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0ZM2 12h20M12 2c5 6 5 14 0 20M12 2c-5 6-5 14 0 20', pin: 'M12 22s7-7 7-12A7 7 0 0 0 5 10c0 5 7 12 7 12ZM14.500 10a2.500 2.500 0 1 1-5 0 2.500 2.500 0 1 1 5 0Z', tag: 'M3 3h9l9 9-9 9-9-9zM7.500 7.500v.1', sun: 'M16 12a4 4 0 1 1-8 0 4 4 0 1 1 8 0ZM12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.500 1.500m11 11L19 19M5 19l1.500-1.500m11-11L19 5', moon: 'M20 14A8.500 8.500 0 1 1 10 4a7 7 0 0 0 10 10Z', compare: 'M8 4v16M16 4v16M3 8h5M3 14h5m8-4h5m-5 6h5', flag: 'M5 22V3h13l-3 5 3 5H5', stack: 'M12 3l10 5-10 5L2 8zM2 12.500l10 5 10-5M2 17l10 5 10-5', list: 'M8 6h13M8 12h13M8 18h13M3.500 6v.1M3.500 12v.1M3.500 18v.1', grid: 'M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z', bolt: 'M13 2 4 14h7l-1 8 9-12h-7z', message: 'M4 4h16v13H9l-5 4z', eye: 'M2 12s4-7 10-7 10 7 10 7-4 7-10 7S2 12 2 12ZM15 12a3 3 0 1 1-6 0 3 3 0 1 1 6 0Z', star: 'M12 3l2.800 5.800 6.200.9-4.500 4.400 1.100 6.300L12 17.400 6.400 20.400l1.100-6.300L3 9.700l6.200-.9z',
} as const
export type IconName = keyof typeof paths
export function Icon({ name, size = 16, className }: { name: IconName; size?: number; className?: string | undefined }) {
  const sw = name === 'more' ? 3.4 : 1.7
  return <svg aria-hidden="true" className={cx('hf-icon', className)} viewBox="0 0 24 24" width={size} height={size}  fill="none" stroke="currentColor" strokeWidth={sw} strokeLinecap="round" strokeLinejoin="round"><path d={paths[name]} /></svg>
}
