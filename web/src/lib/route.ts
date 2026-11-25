// The page is addressed by the URL fragment (#/courses/3), so the server only ever serves index.html at "/".

export type Route =
  | { page: 'courses' }
  | { page: 'course'; id: number }
  | { page: 'job'; id: number }
  | { page: 'settings' }
  | { page: 'missing' };

/** Reads a location hash such as "#/jobs/12". Anything that is not a known address is 'missing'. */
export function parseRoute(hash: string): Route {
  const parts = hash.replace(/^#\/?/, '').split('/').filter(Boolean);
  const [head, rawId, ...rest] = parts;
  if (head === undefined) return { page: 'courses' };
  if (head === 'settings' && rawId === undefined) return { page: 'settings' };
  if (
    (head === 'courses' || head === 'jobs') &&
    rawId !== undefined &&
    rest.length === 0 &&
    /^[1-9]\d{0,15}$/.test(rawId)
  ) {
    return { page: head === 'courses' ? 'course' : 'job', id: Number(rawId) };
  }
  return { page: 'missing' };
}
