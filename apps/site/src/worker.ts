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
  readonly edgeTtlSeconds: number;
  readonly header: string;
}

const IMMUTABLE_POLICY: CachePolicy = {
  edgeTtlSeconds: 31_536_000,
  header: "public, max-age=31536000, immutable",
};

const MEDIA_POLICY: CachePolicy = {
  edgeTtlSeconds: 86_400,
  header: "public, max-age=86400, stale-while-revalidate=604800",
};

const DEFAULT_POLICY: CachePolicy = {
  edgeTtlSeconds: 60,
  header: "public, max-age=60, stale-while-revalidate=300",
};

function cachePolicyFor(subpath: string): CachePolicy {
  if (subpath.startsWith("assets/")) return IMMUTABLE_POLICY;
  if (subpath.startsWith("preview/") || subpath.startsWith("files/")) return MEDIA_POLICY;
  return DEFAULT_POLICY;
}

function getEdgeCache(): Cache | undefined {
  if (typeof globalThis.caches === "undefined") {
    return undefined;
  }
  const storage: CfCacheStorage = globalThis.caches;
  return storage.default;
}

function stripWeakPrefix(tag: string): string {
  return tag.startsWith("W/") ? tag.slice(2) : tag;
}

function matchesIfNoneMatch(header: string | null, etag: string | null): boolean {
  if (!header || !etag) return false;
  const trimmed = header.trim();
  if (trimmed === "*") return true;
  const target = stripWeakPrefix(etag.trim());
  for (const part of trimmed.split(",")) {
    if (stripWeakPrefix(part.trim()) === target) return true;
  }
  return false;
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
      headers: {
        Location: location,
        "Cache-Control": "public, max-age=3600",
      },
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
      const etag = cached.headers.get("etag");
      if (matchesIfNoneMatch(request.headers.get("if-none-match"), etag)) {
        void cached.body?.cancel();
        const notModifiedHeaders = new Headers({ "X-Models-Cache": "HIT" });
        if (etag) notModifiedHeaders.set("ETag", etag);
        const cacheControl = cached.headers.get("cache-control");
        if (cacheControl) notModifiedHeaders.set("Cache-Control", cacheControl);
        const vary = cached.headers.get("vary");
        if (vary) notModifiedHeaders.set("Vary", vary);
        return new Response(null, { status: 304, headers: notModifiedHeaders });
      }
      return withCacheStatus(cached, "HIT", request.method);
    }
  }

  // Joined as text, so every path stays below the upstream viewer.
  const upstreamUrl = new URL(MODELS_UPSTREAM + subpath);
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

  response.headers.set("X-Models-Cache", "MISS");
  return response;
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
