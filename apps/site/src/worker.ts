export const MODELS_UPSTREAM = "https://yldm-ai.github.io/kaji-assets/";
const MODELS_PREFIX = "/models";

export interface WorkerEnv {
  ASSETS: {
    fetch(request: Request): Promise<Response>;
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

function cacheControlFor(subpath: string): string {
  if (subpath.startsWith("assets/")) {
    return "public, max-age=31536000, immutable";
  }
  if (subpath.startsWith("files/")) {
    return "public, max-age=3600, stale-while-revalidate=86400";
  }
  return "public, max-age=60, stale-while-revalidate=300";
}

async function proxyModels(request: Request, url: URL): Promise<Response> {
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
  const upstreamUrl = new URL(subpath, MODELS_UPSTREAM);
  upstreamUrl.search = url.search;

  const forwardHeaders = new Headers();
  for (const name of FORWARDED_REQUEST_HEADERS) {
    const value = request.headers.get(name);
    if (value !== null) {
      forwardHeaders.set(name, value);
    }
  }

  let upstream: Response;
  try {
    upstream = await fetch(upstreamUrl, {
      method: request.method,
      headers: forwardHeaders,
      redirect: "follow",
    });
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
    headers.set("Cache-Control", cacheControlFor(subpath));
  }

  return new Response(request.method === "HEAD" ? null : upstream.body, {
    status: upstream.status,
    statusText: upstream.statusText,
    headers,
  });
}

export default {
  async fetch(request: Request, env: WorkerEnv): Promise<Response> {
    const url = new URL(request.url);
    if (url.pathname === MODELS_PREFIX || url.pathname.startsWith(`${MODELS_PREFIX}/`)) {
      return proxyModels(request, url);
    }
    return env.ASSETS.fetch(request);
  },
};
