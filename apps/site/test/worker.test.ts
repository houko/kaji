import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import worker, { MODELS_UPSTREAM, type ExecutionContextLike, type WorkerEnv } from "../src/worker";

function createEnv(): { env: WorkerEnv; assetsFetch: ReturnType<typeof vi.fn> } {
  const assetsFetch = vi.fn(async () => new Response("site-home", { status: 200 }));
  return {
    env: { ASSETS: { fetch: assetsFetch } },
    assetsFetch,
  };
}

afterEach(() => {
  vi.restoreAllMocks();
  Reflect.deleteProperty(globalThis, "caches");
});

describe("kaji-site /models proxy worker", () => {
  it("redirects /models to /models/ preserving query string", async () => {
    const { env, assetsFetch } = createEnv();
    const res = await worker.fetch(new Request("https://kaji.yldm.ai/models?asset=award"), env);

    expect(res.status).toBe(301);
    expect(res.headers.get("Location")).toBe("/models/?asset=award");
    expect(res.headers.get("Cache-Control")).toBe("public, max-age=3600");
    expect(assetsFetch).not.toHaveBeenCalled();
  });

  it("delegates non-/models paths including /models-extra to ASSETS binding", async () => {
    const { env, assetsFetch } = createEnv();

    const home = await worker.fetch(new Request("https://kaji.yldm.ai/"), env);
    expect(home.status).toBe(200);
    expect(await home.text()).toBe("site-home");

    const sibling = await worker.fetch(new Request("https://kaji.yldm.ai/models-extra"), env);
    expect(sibling.status).toBe(200);
    expect(assetsFetch).toHaveBeenCalledTimes(2);
  });

  it("rejects non-GET/HEAD methods under /models/", async () => {
    const { env } = createEnv();
    const res = await worker.fetch(new Request("https://kaji.yldm.ai/models/catalog.json", { method: "POST" }), env);

    expect(res.status).toBe(405);
    expect(res.headers.get("Allow")).toBe("GET, HEAD");
  });

  it("streams upstream viewer assets and sets immutable cache for hashed bundles", async () => {
    const { env } = createEnv();
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response("console.log('viewer')", {
        status: 200,
        headers: {
          "Content-Type": "application/javascript",
          "Set-Cookie": "should-be-stripped=1",
        },
      }),
    );

    const res = await worker.fetch(new Request("https://kaji.yldm.ai/models/assets/index-CkE0V-XW.js"), env);

    expect(fetchSpy).toHaveBeenCalledTimes(1);
    const [calledUrl, init] = fetchSpy.mock.calls[0] ?? [];
    expect(calledUrl).toBeInstanceOf(URL);
    expect((calledUrl as URL).href).toBe(`${MODELS_UPSTREAM}assets/index-CkE0V-XW.js`);
    expect(init?.method).toBe("GET");
    expect(res.status).toBe(200);
    expect(res.headers.get("Cache-Control")).toBe("public, max-age=31536000, immutable");
    expect(res.headers.get("X-Models-Cache")).toBe("MISS");
    expect(res.headers.get("Set-Cookie")).toBeNull();
    expect(await res.text()).toBe("console.log('viewer')");
  });

  it.each([
    ["https://kaji.yldm.ai/models/https://example.com/page", "https://example.com/page"],
    ["https://kaji.yldm.ai/models///example.com/page", "//example.com/page"],
    ["https://kaji.yldm.ai/models//page", "/page"],
  ])("keeps %s below the upstream viewer", async (address, subpath) => {
    const { env } = createEnv();
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("not found", { status: 404 }));

    await worker.fetch(new Request(address), env);

    expect((fetchSpy.mock.calls[0]?.[0] as URL).href).toBe(MODELS_UPSTREAM + subpath);
  });

  it("caches GET preview GLB responses in edge Cache API and serves subsequent hits", async () => {
    const { env } = createEnv();
    const store = new Map<string, Response>();
    const putSpy = vi.fn(async (req: RequestInfo | URL, res: Response) => {
      const key = req instanceof Request ? req.url : String(req);
      store.set(key, res);
    });
    const matchSpy = vi.fn(async (req: RequestInfo | URL) => {
      const key = req instanceof Request ? req.url : String(req);
      return store.get(key)?.clone();
    });
    Object.defineProperty(globalThis, "caches", {
      configurable: true,
      value: { default: { match: matchSpy, put: putSpy } },
    });

    const pending: Promise<unknown>[] = [];
    const ctx: ExecutionContextLike = {
      waitUntil(promise) {
        pending.push(promise);
      },
    };

    const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response("glb-bytes", {
        status: 200,
        headers: { "Content-Type": "model/gltf-binary" },
      }),
    );

    const url = "https://kaji.yldm.ai/models/preview/studio/cast/01-Tide.glb";
    const first = await worker.fetch(new Request(url), env, ctx);
    await Promise.all(pending);

    expect(first.status).toBe(200);
    expect(first.headers.get("X-Models-Cache")).toBe("MISS");
    expect(first.headers.get("Cache-Control")).toBe("public, max-age=86400, stale-while-revalidate=604800");
    expect(await first.text()).toBe("glb-bytes");
    expect(putSpy).toHaveBeenCalledTimes(1);

    const second = await worker.fetch(new Request(url), env, ctx);
    expect(second.status).toBe(200);
    expect(second.headers.get("X-Models-Cache")).toBe("HIT");
    expect(await second.text()).toBe("glb-bytes");
    expect(fetchSpy).toHaveBeenCalledTimes(1);

    const headHit = await worker.fetch(new Request(url, { method: "HEAD" }), env, ctx);
    expect(headHit.status).toBe(200);
    expect(headHit.headers.get("X-Models-Cache")).toBe("HIT");
    expect(await headHit.text()).toBe("");
    expect(fetchSpy).toHaveBeenCalledTimes(1);
  });

  it("forwards HEAD and Range headers for GLB files", async () => {
    const { env } = createEnv();
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(null, {
        status: 200,
        headers: {
          "Content-Type": "model/gltf-binary",
          "Content-Length": "12600616",
        },
      }),
    );

    const res = await worker.fetch(
      new Request("https://kaji.yldm.ai/models/files/studio/props/award-ai.glb", {
        method: "HEAD",
        headers: { Range: "bytes=0-1023" },
      }),
      env,
    );

    const [calledUrl, init] = fetchSpy.mock.calls[0] ?? [];
    expect(calledUrl).toBeInstanceOf(URL);
    expect((calledUrl as URL).href).toBe(`${MODELS_UPSTREAM}files/studio/props/award-ai.glb`);
    expect(init?.method).toBe("HEAD");
    expect(new Headers(init?.headers).get("range")).toBe("bytes=0-1023");
    expect(res.status).toBe(200);
    expect(res.headers.get("Cache-Control")).toBe("public, max-age=86400, stale-while-revalidate=604800");
    expect(res.headers.get("Content-Length")).toBe("12600616");
  });

  it("returns 304 Not Modified on edge cache hit when If-None-Match matches cached ETag", async () => {
    const { env } = createEnv();
    const store = new Map<string, Response>();
    Object.defineProperty(globalThis, "caches", {
      configurable: true,
      value: {
        default: {
          match: vi.fn(async (req: RequestInfo | URL) => {
            const key = req instanceof Request ? req.url : String(req);
            return store.get(key)?.clone();
          }),
          put: vi.fn(async (req: RequestInfo | URL, res: Response) => {
            const key = req instanceof Request ? req.url : String(req);
            store.set(key, res);
          }),
        },
      },
    });

    const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response("glb-bytes", {
        status: 200,
        headers: { "Content-Type": "model/gltf-binary", ETag: '"abc123"' },
      }),
    );

    const url = "https://kaji.yldm.ai/models/preview/studio/cast/01-Tide.glb";
    await worker.fetch(new Request(url), env);

    const notModified = await worker.fetch(new Request(url, { headers: { "If-None-Match": 'W/"abc123"' } }), env);
    expect(notModified.status).toBe(304);
    expect(notModified.headers.get("X-Models-Cache")).toBe("HIT");
    expect(notModified.headers.get("ETag")).toBe('"abc123"');
    expect(notModified.headers.get("Cache-Control")).toBe("public, max-age=86400, stale-while-revalidate=604800");
    expect(await notModified.text()).toBe("");
    expect(fetchSpy).toHaveBeenCalledTimes(1);
  });

  it("returns 502 when upstream fetch throws", async () => {
    const { env } = createEnv();
    vi.spyOn(console, "error").mockImplementation(() => {});
    vi.spyOn(globalThis, "fetch").mockRejectedValue(new Error("network down"));

    const res = await worker.fetch(new Request("https://kaji.yldm.ai/models/"), env);

    expect(res.status).toBe(502);
    expect(await res.text()).toContain("unavailable");
  });
});
