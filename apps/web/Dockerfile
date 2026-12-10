# syntax=docker/dockerfile:1.7
# Next.js app image (website or admin). Build context: repository root.
#   docker build -f apps/web/Dockerfile --build-arg APP=web --build-arg API_ORIGIN=http://api:8080 .
FROM node:24-alpine AS deps
RUN corepack enable
WORKDIR /repo
COPY package.json pnpm-workspace.yaml pnpm-lock.yaml .npmrc ./
COPY packages/api-client/package.json packages/api-client/
COPY packages/i18n/package.json packages/i18n/
COPY packages/ui/package.json packages/ui/
COPY apps/web/package.json apps/web/
COPY apps/admin/package.json apps/admin/
COPY apps/desktop/package.json apps/desktop/
# "./packages/*" is selected explicitly so the shared packages' devDependencies
# (React types) are installed: Next.js type-checks their sources during the build.
RUN --mount=type=cache,target=/root/.local/share/pnpm/store \
    pnpm install --frozen-lockfile --filter "./apps/web..." --filter "./apps/admin..." --filter "./packages/*"

FROM deps AS build
ARG APP=web
# Rewrites to the API are resolved at build time by Next.js.
ARG API_ORIGIN=http://api:8080
ENV API_ORIGIN=${API_ORIGIN} NEXT_TELEMETRY_DISABLED=1
# Every workspace tsconfig extends the root base config.
COPY tsconfig.base.json ./
COPY packages ./packages
COPY apps/${APP} ./apps/${APP}
RUN pnpm --filter "@patrik/${APP}" build

FROM node:24-alpine AS runtime
ARG APP=web
ENV NODE_ENV=production NEXT_TELEMETRY_DISABLED=1 HOSTNAME=0.0.0.0 PORT=3000
WORKDIR /app
COPY --from=build --chown=node:node /repo/apps/${APP}/.next/standalone ./
COPY --from=build --chown=node:node /repo/apps/${APP}/.next/static ./apps/${APP}/.next/static
USER node
EXPOSE 3000
ENV APP=${APP}
CMD ["sh", "-c", "node apps/${APP}/server.js"]
