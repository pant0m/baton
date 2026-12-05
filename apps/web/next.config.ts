import type { NextConfig } from "next";

const apiUrl = (process.env.BATON_API_URL || "http://127.0.0.1:8080").replace(/\/+$/, "");

const config: NextConfig = {
  ...(process.env.BATON_NEXT_STANDALONE === "1" ? { output: "standalone" } : {}),
  agentRules: false,
  transpilePackages: ["@baton/editor", "@baton/core", "@baton/ui", "@baton/views"],
  async headers() {
    return [{
      source: "/:path*",
      headers: [
        { key: "Content-Security-Policy", value: "frame-ancestors 'none'" },
        { key: "X-Frame-Options", value: "DENY" },
      ],
    }];
  },
  async rewrites() {
    return [{ source: "/api/:path*", destination: `${apiUrl}/api/:path*` }];
  },
  async redirects() {
    return [{ source: "/invites/:token(bati_[^/]+)", destination: "/invite/:token", permanent: false }];
  },
};

export default config;
