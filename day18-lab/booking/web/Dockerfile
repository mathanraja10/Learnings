# syntax=docker/dockerfile:1
FROM node:22-alpine AS build
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci
COPY . .
# Empty = same-origin: nginx below forwards /api to Laravel, so the browser never needs CORS in staging.
ARG VITE_API_URL=""
ENV VITE_API_URL=$VITE_API_URL
# Public key of the Reverb app (not a secret). Host/port are left unset: the browser connects to the page's own origin, nginx forwards /app.
ARG VITE_REVERB_KEY=booking-staging-key
ENV VITE_REVERB_KEY=$VITE_REVERB_KEY
RUN npm run build

FROM nginx:1.27-alpine
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /app/dist /usr/share/nginx/html
EXPOSE 80
HEALTHCHECK CMD wget -qO- http://127.0.0.1/ >/dev/null || exit 1
