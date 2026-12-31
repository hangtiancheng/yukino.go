import MinimizerPlugin from "minimizer-webpack-plugin";
import HtmlWebpackPlugin from "html-webpack-plugin";
import path from "node:path";
import webpack, { type Configuration } from "webpack";

export default {
  entry: ["../internal/storage/web/theme-icon.js", "./src/main.tsx"],
  experiments: { css: true },
  optimization: {
    minimizer: [new MinimizerPlugin({ extractComments: false })],
  },
  output: {
    path: path.resolve(import.meta.dirname, "../internal/storage/web"),
    filename: "storage.js",
  },
  resolve: { extensions: [".tsx", ".ts", ".js"] },
  plugins: [
    new HtmlWebpackPlugin({
      template: "./index.html",
      minify: false,
      inject: false,
      cache: false,
    }),
    (compiler) => {
      compiler.hooks.compilation.tap("RemoveInlinedScript", (compilation) => {
        HtmlWebpackPlugin.getCompilationHooks(compilation).afterEmit.tap(
          "RemoveInlinedScript",
          (data) => {
            compilation.deleteAsset("storage.js");
            return data;
          },
        );
      });
    },
    new webpack.optimize.LimitChunkCountPlugin({ maxChunks: 1 }),
    new webpack.DefinePlugin({
      SENTRY_DSN: JSON.stringify(process.env.SENTRY_DSN || ""),
    }),
  ],
  module: {
    rules: [
      {
        test: /\.tsx?$/,
        exclude: /node_modules/,
        loader: "ts-loader",
        options: {
          transpileOnly: true,
          compilerOptions: { noEmit: false, allowImportingTsExtensions: false },
        },
      },
      { test: /\.svg$/, type: "asset/source" },
      {
        test: /\.css$/,
        type: "css/auto",
        parser: { exportType: "style" },
        loader: "postcss-loader",
        options: { postcssOptions: { plugins: ["@tailwindcss/postcss"] } },
      },
    ],
  },
} satisfies Configuration;
