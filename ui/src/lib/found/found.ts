export const TIMES = [0, 1, 6, 24, 168]

export const every = (h: number) =>
  h === 0 ? 'only when asked' : h === 1 ? 'every hour' : h === 24 ? 'every day' : h === 168 ? 'every week' : `every ${h} hours`
