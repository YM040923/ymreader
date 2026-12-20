const paths = {
  cloud: 'M6 19a4.5 4.5 0 0 1-1-8.9A7 7 0 0 1 18.5 9a5 5 0 0 1 .5 10Z',
  local: 'M2 14l3-9h14l3 9v4a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2ZM2 14h20M6 17h1m3 0h1',
  multi: 'M8 2h12a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2ZM2 7v13a2 2 0 0 0 2 2h13m-7-12 3 3 5-6',
  show: 'M2 12Q12-4 22 12 12 28 2 12ZM15.5 12a3.5 3.5 0 1 1-7 0 3.5 3.5 0 1 1 7 0',
  hide: 'M3 3l18 18M9 5.3Q16 3 22 12l-3 4M6 7l-4 5q6 10 15 6M9 9a4.2 4.2 0 0 0 6 6',
  works: 'M12 6q-4-3-10-1v14q6-2 10 1 5-3 10-1V5q-5-2-10 1v14',
  files: 'M8 4q0-2 2-2h6l5 5v9q0 2-2 2h-9q-2 0-2-2ZM15 2v6h6M4 6v14q0 2 2 2h10',
  heart: 'M20.8 5.3A5.6 5.6 0 0 0 13 5l-1 1-1-1A5.7 5.7 0 0 0 3 13L12 21l9-8a5.6 5.6 0 0 0-.2-7.7Z',
  status: 'M12 3a9 9 0 1 0 9 9M16 3.9l1 .5m2.5 2.5.7 1M12 8v4l3 2',
  filter: 'M3 6h5m4 0h9M3 18h9m4 0h5M8 4v4h4V4Zm4 12v4h4v-4Z',
  folder: 'M3 18V6q0-2 2-2h5l3 3h7q2 0 2 2v9q0 2-2 2H5q-2 0-2-2Zm0-8h19',
  dice: 'M6 3h12q3 0 3 3v12q0 3-3 3H6q-3 0-3-3V6q0-3 3-3ZM7.6 7.6h.5v.5h-.5Zm4.2 4.2h.5v.5h-.5ZM16 16h.5v.5H16Z',
  more: 'M4 12h.6M11.7 12h.6m7.1 0h.6',
  down: 'm6 9 6 6 6-6',
  asc: 'M12 20V4m-7 7 7-7 7 7',
  desc: 'M12 4v16m-7-7 7 7 7-7',
  grid: 'M4 3h5a1 1 0 0 1 1 1v5a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1Zm11 0h5q1 0 1 1v5q0 1-1 1h-5q-1 0-1-1V4q0-1 1-1ZM4 14h5q1 0 1 1v5q0 1-1 1H4q-1 0-1-1v-5q0-1 1-1Zm11 0h5q1 0 1 1v5q0 1-1 1h-5q-1 0-1-1v-5q0-1 1-1Z',
  list: 'M3 5h1m4 0h13M3 12h1m4 0h13M3 19h1m4 0h13',
  check: 'm4 12 5 5L20 6',
  close: 'm6 6 12 12M6 18 18 6',
  reset: 'M3 10a9 9 0 1 1 2 8M3 4v6h6',
  copy: 'M8 8h13v13H8ZM3 16V3h13',
};

export function ShelfIcon({ name }: { name: keyof typeof paths }) {
  return <svg className={`shelf-icon icon-${name}`} viewBox="0 0 24 24" aria-hidden="true"><path d={paths[name]} /></svg>;
}
