import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import ts from 'typescript';

// Exercise the actual query builder, HTTP adapter and hook without a DOM or server.
function load(path, imports = {}) {
  const source = fs.readFileSync(new URL(`../src/${path}.ts`, import.meta.url), 'utf8');
  const code = ts.transpileModule(source, {
    compilerOptions: { target: ts.ScriptTarget.ES2020, module: ts.ModuleKind.CommonJS },
  }).outputText;
  const exports = {};
  vm.runInNewContext(code, {
    exports, require: id => imports[id], URLSearchParams, AbortController,
    window: { addEventListener() {}, removeEventListener() {} },
  });
  return exports;
}

const model = load('lib/work-model');
const requests = [];
let respond = page => ({ page, totalPages: 10, works: [], nextCursor: `next+${page}/=` });
const api = load('api/works', {
  '@/lib/work-model': model,
  '@/lib/apiClient': { apiClient: { get(url, { signal }) {
    const params = new URL(url, 'https://example.invalid').searchParams;
    requests.push({ params, signal });
    return respond(Number(params.get('page')));
  } } },
});
const refs = [];
let index, cleanup, user = 'one';
const hook = load('hooks/useWorks', {
  '@/api/works': api, '@/lib/work-model': model, '@/hooks/useComicList': {},
  '@/lib/base-path': { getBasePath: () => '/reader' },
  '@/lib/auth-context': { useAuth: () => ({ user: { id: user, role: 'user' } }) },
  react: {
    useRef: initial => refs[index++] ??= { current: initial },
    useState: () => [undefined, () => {}], useCallback: fn => fn,
    useEffect: fn => { cleanup = fn(); },
  },
});
async function visit(page, cursor, options = {}) {
  cleanup?.();
  index = 0;
  hook.useWorks({ page, pageSize: 24, libraryIds: ['a'], ...options });
  await new Promise(resolve => setImmediate(resolve));
  const { params, signal } = requests.at(-1);
  assert.equal(params.get('page'), String(page));
  assert.equal(params.get('cursor'), cursor);
  assert.equal(signal.aborted, false);
  if (requests.length > 1) assert.equal(requests.at(-2).signal.aborted, true);
}
await visit(1, null);
await visit(2, 'next+1/=');
await visit(7, null);
await visit(8, 'next+7/=');
await visit(7, null);
await visit(8, null, { tags: ['new'] });
await visit(9, null, { libraryIds: ['b'] });
user = 'two';
await visit(10, null, { libraryIds: ['b'] });
hook.invalidateWorksCache();
await visit(11, null, { libraryIds: ['b'] });
cleanup();

let attempt = 0;
respond = page => {
  if (page === 1) attempt++;
  return { works: [{ id: `${attempt}:${page}` }], page, totalPages: 2,
    nextCursor: page === 1 ? `snapshot${attempt}` : undefined,
    cursorAccepted: page === 2 && attempt === 2 };
};
const works = await api.fetchAllWorks();
assert.deepEqual(Array.from(works, work => work.id), ['2:1', '2:2']);
assert.deepEqual(requests.slice(-4).map(r => r.params.get('cursor')), [null, 'snapshot1', null, 'snapshot2']);
respond = page => ({ works: [{ id: page }], page, totalPages: 2 });
assert.equal((await api.fetchAllWorks()).length, 2);
assert.equal(requests.at(-1).params.has('cursor'), false);
console.log('Work pagination: sequential requests, jumps, scope, cancellation, restart and legacy responses passed.');
