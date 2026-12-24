import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import { get as httpGet } from "node:http";
import { get as httpsGet } from "node:https";
import { extname, isAbsolute, join } from "node:path";
import { promisify } from "node:util";
import { gunzip } from "node:zlib";

const decompress = promisify(gunzip);
const javascript = ["text/javascript", "application/javascript"];
const types = {
  ".html": ["text/html"],
  ".js": javascript,
  ".mjs": javascript,
  ".css": ["text/css"],
  ".json": ["application/json"],
  ".map": ["application/json"],
  ".webmanifest": ["application/manifest+json"],
  ".txt": ["text/plain"],
  ".xml": ["application/xml", "text/xml"],
  ".svg": ["image/svg+xml"],
  ".ico": ["image/x-icon", "image/vnd.microsoft.icon"],
  ".png": ["image/png"],
  ".jpg": ["image/jpeg"],
  ".jpeg": ["image/jpeg"],
  ".gif": ["image/gif"],
  ".webp": ["image/webp"],
  ".avif": ["image/avif"],
  ".woff": ["font/woff", "application/font-woff"],
  ".woff2": ["font/woff2", "application/font-woff2"],
  ".ttf": ["font/ttf", "application/x-font-ttf"],
  ".otf": ["font/otf", "application/x-font-opentype"],
  ".wasm": ["application/wasm"],
  ".bin": ["application/octet-stream"],
  ".pdf": ["application/pdf"],
  ".mp4": ["video/mp4"],
  ".webm": ["video/webm"],
};

function sourceFile(dist, url) {
  const pathname = decodeURIComponent(url.pathname);
  if (["/", "/products", "/categories"].includes(pathname)) {
    return join(dist, "index.html");
  }
  const parts = pathname.slice(1).split("/");
  if (parts.some((part) => part === ".." || /[\\:\0]/.test(part))) {
    throw new Error("invalid asset path");
  }
  return join(dist, ...parts);
}

// Unlike fetch, node:http leaves the content coding intact for hashing.
function request(url, encoding) {
  const get = url.protocol === "https:" ? httpsGet : httpGet;
  return new Promise((resolve, reject) => {
    const req = get(url, {
      headers: { "Accept-Encoding": encoding },
      signal: AbortSignal.timeout(30_000),
    }, resolve);
    req.on("error", reject);
  });
}

async function verifyPath(base, dist, path, encoding) {
  if (typeof path !== "string" || !path.startsWith("/") || path.startsWith("//")) {
    throw new Error("expected an absolute URL path");
  }
  const url = new URL(path, base);
  if (url.origin !== base.origin) throw new Error("unexpected URL origin");
  const file = sourceFile(dist, url);
  const ext = extname(file).toLowerCase();
  const allowed = types[ext];
  if (!allowed) throw new Error(`no MIME rule for ${ext || file}`);
  const expected = await readFile(file);
  const response = await request(url, encoding);
  try {
    if (response.statusCode !== 200) {
      throw new Error(`expected HTTP 200, got ${response.statusCode}`);
    }
    const headers = response.headers;
    const type = headers["content-type"]?.split(";")[0].trim().toLowerCase();
    if (!allowed.includes(type)) {
      throw new Error(`expected ${allowed.join(" or ")}, got ${type || "no Content-Type"}`);
    }
    const actual = (headers["content-encoding"] ?? "identity").trim().toLowerCase();
    const requireGzip = encoding === "gzip" && (allowed === javascript || ext === ".css");
    if (actual !== encoding && !(actual === "identity" && !requireGzip)) {
      throw new Error(`expected ${encoding}, got Content-Encoding: ${actual}`);
    }

    const chunks = [];
    for await (const chunk of response) chunks.push(chunk);
    const wire = Buffer.concat(chunks);
    const body = actual === "gzip"
      ? await decompress(wire, { maxOutputLength: expected.length + 1 })
      : wire;
    if (body.length !== expected.length) {
      throw new Error(`expected ${expected.length} decoded bytes, got ${body.length}`);
    }
    if (!body.equals(expected)) throw new Error(`content differs from ${file}`);
    return {
      path,
      encoding: actual,
      bytes: body.length,
      sha256: createHash("sha256").update(wire).digest("hex"),
      type,
    };
  } finally {
    response.destroy();
  }
}

export async function verify({ baseURL, dist, paths, encoding }) {
  const base = new URL(baseURL);
  if (!["http:", "https:"].includes(base.protocol)) throw new TypeError("expected HTTP(S) baseURL");
  if (!isAbsolute(dist)) throw new TypeError("dist must be absolute");
  if (!Array.isArray(paths)) throw new TypeError("paths must be an array");
  if (!["identity", "gzip"].includes(encoding)) throw new TypeError("expected identity or gzip");

  const results = [];
  for (const path of paths) {
    try {
      results.push(await verifyPath(base, dist, path, encoding));
    } catch (cause) {
      throw new Error(`${base.origin} ${path} (${encoding}): ${cause.message}`, { cause });
    }
  }
  return results;
}
