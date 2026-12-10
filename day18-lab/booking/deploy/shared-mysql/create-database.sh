#!/bin/sh
# Gives one project its own database and its own user (the user can only touch that database).
#   ./create-database.sh <database> <user> <password>
# Safe to re-run: it also resets the user's password.
set -eu
[ $# -eq 3 ] || { echo "usage: $0 <database> <user> <password>" >&2; exit 1; }
docker exec -i mysql sh -c 'mysql -uroot -p"$MYSQL_ROOT_PASSWORD"' <<SQL
CREATE DATABASE IF NOT EXISTS \`$1\` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE USER IF NOT EXISTS '$2'@'%' IDENTIFIED BY '$3';
ALTER USER '$2'@'%' IDENTIFIED BY '$3';
GRANT ALL PRIVILEGES ON \`$1\`.* TO '$2'@'%';
FLUSH PRIVILEGES;
SQL
echo "ready: database '$1', user '$2'"
