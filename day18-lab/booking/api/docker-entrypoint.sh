#!/bin/sh
set -e
cd /var/www/html

# Only the web container migrates; the worker and scheduler reuse the image and must not race it.
if [ "$RUN_MIGRATIONS" = "true" ]; then
  php artisan migrate --force
  [ "$SEED_DEMO_DATA" = "true" ] && [ "$(php artisan tinker --execute='echo App\Models\User::count();' 2>/dev/null | tail -1)" = "0" ] && php artisan db:seed --force
  php artisan storage:link 2>/dev/null || true
  php artisan config:cache && php artisan route:cache
fi

exec "$@"
