import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiError, api, setCsrfToken } from './api.ts';

interface Call {
  path: string;
  method: string;
  headers: Record<string, string>;
  body: unknown;
}

/** Replaces fetch with one that records the request and answers with the given status and body. */
function answer(status: number, body?: unknown): Call[] {
  const calls: Call[] = [];
  vi.stubGlobal('fetch', async (path: string, init: RequestInit) => {
    calls.push({
      path,
      method: init.method ?? 'GET',
      headers: init.headers as Record<string, string>,
      body: init.body,
    });
    return new Response(body === undefined ? null : JSON.stringify(body), { status });
  });
  return calls;
}

afterEach(() => {
  vi.unstubAllGlobals();
  setCsrfToken('');
});

describe('api', () => {
  it('sends the CSRF token with every state-changing request and with no read', async () => {
    setCsrfToken('token-1');
    const calls = answer(200, []);
    await api.courses();
    await api.createCourse('OS');
    await api.deleteKey('deepseek');
    await api.cancelJob(3);
    expect(calls.map((c) => [c.method, c.path, c.headers['X-CSRF-Token']])).toEqual([
      ['GET', '/api/courses', undefined],
      ['POST', '/api/courses', 'token-1'],
      ['DELETE', '/api/keys/deepseek', 'token-1'],
      ['POST', '/api/jobs/3/cancel', 'token-1'],
    ]);
    expect(calls[1]?.body).toBe('{"name":"OS"}');
  });

  it('uploads a file as a form and leaves the content type to the browser', async () => {
    setCsrfToken('token-1');
    const calls = answer(201, { id: 1 });
    await api.uploadMaterial(7, new File(['x'], 'week1.pdf'));
    expect(calls[0]?.path).toBe('/api/courses/7/materials');
    expect(calls[0]?.body).toBeInstanceOf(FormData);
    expect(calls[0]?.headers['Content-Type']).toBeUndefined();
  });

  it("turns a refusal into the server's reason code, not its text", async () => {
    answer(422, { code: 'no_text', message: 'No text could be taken from this file.' });
    const failure = await api.course(1).catch((error: unknown) => error);
    expect(failure).toBeInstanceOf(ApiError);
    expect(failure).toMatchObject({ status: 422, code: 'no_text' });
    expect(String(failure)).not.toContain('No text could be taken');
  });

  it('copes with an error that is not JSON and with no connection', async () => {
    vi.stubGlobal('fetch', async () => new Response('<html>502</html>', { status: 502 }));
    await expect(api.courses()).rejects.toMatchObject({ status: 502, code: 'unknown' });
    vi.stubGlobal('fetch', async () => {
      throw new TypeError('failed to fetch');
    });
    await expect(api.courses()).rejects.toMatchObject({ status: 0, code: 'network' });
  });

  it('accepts an empty answer', async () => {
    answer(204);
    await expect(api.deleteCourse(1)).resolves.toBeUndefined();
  });
});
