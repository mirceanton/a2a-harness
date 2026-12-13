# syntax=docker/dockerfile:1
# Stage 1: build the SvelteKit SPA
FROM node:26-alpine AS build
WORKDIR /app

RUN npm install -g npm@latest

COPY package.json package-lock.json ./
RUN npm ci

COPY . ./
RUN npm run build

# Stage 2: serve with nginx-unprivileged
FROM nginxinc/nginx-unprivileged:1.27-alpine

COPY --from=build /app/build /usr/share/nginx/html

COPY nginx.conf /etc/nginx/conf.d/default.conf

EXPOSE 8080

ARG IMAGE_SOURCE="https://github.com/mirceanton/a2a-harness"
ARG REVISION
ARG VERSION
LABEL org.opencontainers.image.source=${IMAGE_SOURCE} \
      org.opencontainers.image.revision=${REVISION} \
      org.opencontainers.image.version=${VERSION} \
      org.opencontainers.image.title="a2a-harness frontend"

USER nginx
CMD ["nginx", "-g", "daemon off;"]