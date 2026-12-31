# syntax=docker/dockerfile:1

FROM node:24-alpine AS build
WORKDIR /workspace/yukino.go
RUN npm install -g pnpm@12.10.1
COPY --from=litjsx /package.json ../yukino.js/packages/lit-jsx/
COPY --from=litjsx /dist/ ../yukino.js/packages/lit-jsx/dist/
COPY --from=sentrysdk /package.json ../yukino-sentry/sentry/
COPY --from=sentrysdk /dist/ ../yukino-sentry/sentry/dist/
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY apps/task_flow/client/package.json apps/task_flow/client/
RUN HUSKY=0 pnpm install --frozen-lockfile
COPY apps/task_flow/client/ apps/task_flow/client/
RUN pnpm --dir apps/task_flow/client run build

FROM nginx:1.27-alpine
COPY apps/task_flow/client/nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /workspace/yukino.go/apps/task_flow/client/dist /usr/share/nginx/html
EXPOSE 80
