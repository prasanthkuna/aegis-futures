import type { NextConfig } from "next";
const nextConfig: NextConfig = {
  reactStrictMode: true,
  async redirects() {
    return [
      { source: "/trades", destination: "/history", permanent: false },
      { source: "/alerts", destination: "/safety", permanent: false },
    ];
  },
};
export default nextConfig;
