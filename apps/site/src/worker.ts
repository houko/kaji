export const MODELS_UPSTREAM = "https://yldm-ai.github.io/kaji-assets/";
const MODELS_PREFIX = "/models";

export interface WorkerEnv {
  ASSETS: {
    fetch(request: Request): Promise<Response>;
  };
}

export interface ExecutionContextLike {
  waitUntil(promise: Promise<unknown>): void;
}

interface CfCacheStorage extends CacheStorage {
  default?: Cache;
}

interface CfRequestInit extends RequestInit {
  cf?: {
    cacheEverything?: boolean;
    cacheTtlByStatus?: Record<string, number>;
  };
}

const FORWARDED_REQUEST_HEADERS = ["accept", "accept-encoding", "if-modified-since", "if-none-match", "range"] as const;

const HOP_BY_HOP_HEADERS = [
  "connection",
  "keep-alive",
  "proxy-authenticate",
  "proxy-authorization",
  "set-cookie",
  "te",
  "trailer",
  "transfer-encoding",
  "upgrade",
] as const;

interface CachePolicy {
  edgeTtlSeconds: number;
  header: string;
}

function cachePolicyFor(subpath: string): CachePolicy {
  if (subpath.startsWith("assets/")) {
    return {
      edgeTtlSeconds: 31_536_000,
      header: "public, max-age=31536000, immutable",
    };
  }
  if (subpath.startsWith("preview/") || subpath.startsWith("files/")) {
    return {
      edgeTtlSeconds: 86_400,
      header: "public, max-age=86400, stale-while-revalidate=604800",
    };
  }
  return {
    edgeTtlSeconds: 60,
    header: "public, max-age=60, stale-while-revalidate=300",
  };
}

function getEdgeCache(): Cache | undefined {
  if (typeof globalThis.caches === "undefined") {
    return undefined;
  }
  const storage: CfCacheStorage = globalThis.caches;
  return storage.default;
}

function withCacheStatus(response: Response, status: "HIT" | "MISS", method: string): Response {
  const headers = new Headers(response.headers);
  headers.set("X-Models-Cache", status);
  return new Response(method === "HEAD" ? null : response.body, {
    status: response.status,
    statusText: response.statusText,
    headers,
  });
}

async function proxyModels(request: Request, url: URL, ctx?: ExecutionContextLike): Promise<Response> {
  if (url.pathname === MODELS_PREFIX) {
    const location = `${MODELS_PREFIX}/${url.search}`;
    return new Response(null, {
      status: 301,
      headers: { Location: location },
    });
  }

  if (request.method !== "GET" && request.method !== "HEAD") {
    return new Response("Method Not Allowed", {
      status: 405,
      headers: { Allow: "GET, HEAD" },
    });
  }

  const subpath = url.pathname.slice(`${MODELS_PREFIX}/`.length);
  const policy = cachePolicyFor(subpath);
  const hasRange = request.headers.has("range");
  const edgeCache = hasRange ? undefined : getEdgeCache();
  const cacheKey = new Request(url.toString(), { method: "GET" });

  if (edgeCache) {
    const cached = await edgeCache.match(cacheKey);
    if (cached) {
      return withCacheStatus(cached, "HIT", request.method);
    }
  }

  const upstreamUrl = new URL(subpath, MODELS_UPSTREAM);
  upstreamUrl.search = url.search;

  const forwardHeaders = new Headers();
  for (const name of FORWARDED_REQUEST_HEADERS) {
    const value = request.headers.get(name);
    if (value !== null) {
      forwardHeaders.set(name, value);
    }
  }

  const fetchInit: CfRequestInit = {
    method: request.method,
    headers: forwardHeaders,
    redirect: "follow",
    cf: {
      cacheEverything: true,
      cacheTtlByStatus: {
        "200-299": policy.edgeTtlSeconds,
        "404": 30,
        "500-599": 0,
      },
    },
  };

  let upstream: Response;
  try {
    upstream = await fetch(upstreamUrl, fetchInit);
  } catch (err) {
    console.error(
      JSON.stringify({
        event: "models_proxy_upstream_error",
        path: url.pathname,
        error: err instanceof Error ? err.message : String(err),
      }),
    );
    return new Response("Upstream assets viewer unavailable", {
      status: 502,
      headers: { "Content-Type": "text/plain; charset=utf-8" },
    });
  }

  const headers = new Headers(upstream.headers);
  for (const name of HOP_BY_HOP_HEADERS) {
    headers.delete(name);
  }
  if (upstream.status === 200 || upstream.status === 206) {
    headers.set("Cache-Control", policy.header);
  }

  const response = new Response(request.method === "HEAD" ? null : upstream.body, {
    status: upstream.status,
    statusText: upstream.statusText,
    headers,
  });

  if (edgeCache && request.method === "GET" && upstream.status === 200) {
    const storePromise = edgeCache.put(cacheKey, response.clone());
    if (ctx) {
      ctx.waitUntil(storePromise);
    } else {
      await storePromise;
    }
  }

  return withCacheStatus(response, "MISS", request.method);
}

export default {
  async fetch(request: Request, env: WorkerEnv, ctx?: ExecutionContextLike): Promise<Response> {
    const url = new URL(request.url);
    if (url.pathname === MODELS_PREFIX || url.pathname.startsWith(`${MODELS_PREFIX}/`)) {
      return proxyModels(request, url, ctx);
    }
    return env.ASSETS.fetch(request);
  },
};
