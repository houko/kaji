import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import worker, { MODELS_UPSTREAM, type WorkerEnv } from "../src/worker";

function createEnv(): { env: WorkerEnv; assetsFetch: ReturnType<typeof vi.fn> } {
  const assetsFetch = vi.fn(async () => new Response("site-home", { status: 200 }));
  return {
    env: { ASSETS: { fetch: assetsFetch } },
    assetsFetch,
  };
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe("kaji-site /models proxy worker", () => {
  it("redirects /models to /models/ preserving query string", async () => {
    const { env, assetsFetch } = createEnv();
    const res = await worker.fetch(new Request("https://kaji.yldm.ai/models?asset=award"), env);

    expect(res.status).toBe(301);
    expect(res.headers.get("Location")).toBe("/models/?asset=award");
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
    expect(res.headers.get("Set-Cookie")).toBeNull();
    expect(await res.text()).toBe("console.log('viewer')");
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
    expect(res.headers.get("Cache-Control")).toBe("public, max-age=3600, stale-while-revalidate=86400");
    expect(res.headers.get("Content-Length")).toBe("12600616");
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
