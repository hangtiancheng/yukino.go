import type { Config } from "prettier";

const config: Config = {
  tailwindStylesheet: "./src/index.css",
  plugins: ["prettier-plugin-tailwindcss"],
};

export default config;
