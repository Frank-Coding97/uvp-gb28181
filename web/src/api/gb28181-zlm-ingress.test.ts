import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { beforeEach, describe, expect, it, vi } from "vitest";

const request = vi.hoisted(() => vi.fn());
vi.mock("@/utils/http", () => ({ http: { request } }));
vi.mock("@/api/utils", () => ({ baseUrlApi: (path: string) => `/api/${path}` }));

import {
  createZLMPullProxy,
  deleteZLMPullProxy,
  listZLMPullProxies,
  listZLMPushProxies,
  preflightDeleteZLMPullProxy,
  type ZLMProxyDeleteRequest
} from "./gb28181-zlm-ingress";

const media = { schema: "rtsp", vhost: "__defaultVhost__", app: "live", stream: "camera/1" };

describe("ZLM ingress API", () => {
  beforeEach(() => {
    request.mockReset();
    request.mockResolvedValue({ code: 0, message: "", data: {} });
  });

  it("lists typed ingress resources through UVP and forwards AbortSignal", async () => {
    const controller = new AbortController();
    await listZLMPullProxies(9, { page: 2, pageSize: 50 }, controller.signal);
    await listZLMPushProxies(9, { page: 1, pageSize: 20 }, controller.signal);

    expect(request).toHaveBeenNthCalledWith(1, "get", "/api/gb28181/zlm/nodes/9/proxies/pull", {
      params: { page: 2, pageSize: 50 },
      signal: controller.signal
    });
    expect(request).toHaveBeenNthCalledWith(2, "get", "/api/gb28181/zlm/nodes/9/proxies/push", {
      params: { page: 1, pageSize: 20 },
      signal: controller.signal
    });
  });

  it("keeps source URLs in request bodies and never reconstructs a ZLM endpoint", async () => {
    await createZLMPullProxy(9, { media, sourceUrl: "rtsp://user:pass@example.test/live?token=hidden", retryCount: 2 });

    expect(request).toHaveBeenNthCalledWith(1, "post", "/api/gb28181/zlm/nodes/9/proxies/pull", {
      data: { nodeId: 9, media, sourceUrl: "rtsp://user:pass@example.test/live?token=hidden", retryCount: 2 }
    });
  });

  it("binds proxy deletion to explicit preflight data", async () => {
    const deletion: ZLMProxyDeleteRequest = { nodeId: 9, key: "opaque/key", media, fingerprint: "fp" };
    await preflightDeleteZLMPullProxy(9, "opaque/key", deletion);
    await deleteZLMPullProxy(9, "opaque/key", deletion);

    const encoded = "opaque%2Fkey";
    expect(request).toHaveBeenNthCalledWith(1, "post", `/api/gb28181/zlm/nodes/9/proxies/pull/${encoded}/preflight`, {
      data: deletion
    });
    expect(request).toHaveBeenNthCalledWith(2, "delete", `/api/gb28181/zlm/nodes/9/proxies/pull/${encoded}`, { data: deletion });
  });

  it("contains no arbitrary or direct ZLM API surface", () => {
    const source = readFileSync(resolve(process.cwd(), "src/api/gb28181-zlm-ingress.ts"), "utf8");
    expect(source).not.toMatch(/\/index\/api\//i);
    expect(source).not.toMatch(/apiSecret|[?&]secret=/i);
    expect(source).not.toMatch(/apiName|endpointName/i);
  });
});
