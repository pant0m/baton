import type { NextConfig } from "next";

const apiUrl = (process.env.BATON_API_URL || "http://localhost:8080").replace(/\/+$/, "");

const config: NextConfig = {
  agentRules: false,
  transpilePackages: ["@baton/core", "@baton/ui", "@baton/views"],
  async rewrites() {
    return [{ source: "/api/:path*", destination: `${apiUrl}/api/:path*` }];
  },
};

export default config;
