# Build stage
FROM node:26.14.0-alpine AS builder

# Accept build arguments
ARG BUILD_NUMBER=dev
ARG GIT_COMMIT
ARG BUILD_TIME

WORKDIR /app
COPY package*.json ./
RUN npm ci

COPY . .

# Replace version placeholder in environment file before build
RUN sed -i "s/__VERSION__/${BUILD_NUMBER}/g" src/environments/environment.prod.ts

RUN npm run build -- --configuration=production

# Compress once here for gzip_static in nginx.conf
RUN find dist/frontend/browser -type f \( -name '*.js' -o -name '*.css' -o -name '*.html' -o -name '*.svg' \) -exec gzip -9 -k {} +

# Production stage
# nginx comes from Alpine itself: the official nginx images are still based on
# Alpine 3.24, which lacks some busybox fixes.
FROM alpine:3.25.1

# The upgrade pulls in security fixes published after the base image was built
RUN apk upgrade --no-cache && apk add --no-cache nginx

# Create temp directories for read-only filesystem and set permissions
RUN mkdir -p /var/cache/nginx /tmp/nginx-client-body /tmp/nginx-proxy /tmp/nginx-fastcgi /tmp/nginx-uwsgi /tmp/nginx-scgi && \
    mkdir -p /usr/share/nginx/html && \
    chown -R nginx:nginx /tmp/nginx-* /var/cache/nginx /usr/share/nginx/html && \
    chmod -R 755 /tmp/nginx-* /var/cache/nginx

# Copy custom nginx config
COPY nginx.conf /etc/nginx/nginx.conf

# Copy built app
COPY --from=builder /app/dist/frontend/browser /usr/share/nginx/html

# Set ownership and permissions
RUN chown -R nginx:nginx /usr/share/nginx/html

# Expose port
EXPOSE 8080

# Run as nginx user
USER nginx

STOPSIGNAL SIGQUIT

# -e: the built-in error log path is not writable for the user the chart sets
CMD ["nginx", "-e", "/dev/stderr", "-g", "daemon off;"]
