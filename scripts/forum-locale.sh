#!/usr/bin/env bash
# Un phpBB vero sul Mac, con l'estensione del bridge (ADR 0008), per provarla prima del forum di
# produzione (#44). PHP nativo e SQLite in tmp/forum/ (fuori da git): niente docker, perché il
# controller risponde solo a 127.0.0.1 e da un container le chiamate arriverebbero da un altro IP.
# L'estensione è un link a ext/gerbillo/bridge: le modifiche valgono subito.
#
# Installa phpBB se manca, poi lo serve su http://127.0.0.1:8095/ fino a Ctrl-C. Lo usa
# scripts/locale.sh forum. Utenti di prova, tutti con la password admin12345 (group_id di
# testdata/config/groups.yaml):
#   admin        2 REGISTERED, 4 GLOBAL_MODERATORS, 5 ADMINISTRATORS: Amministratori
#   moderatore   2, 4: Moderatori
#   utente       2: Utenti del forum
# Per ripartire da zero: rm -rf tmp/forum
set -euo pipefail
cd "$(dirname "$0")/.."
versione=3.3.19
dir=$PWD/tmp/forum
php=$dir/phpBB3
db=$dir/forum.sqlite

if [ ! -f "$php/config.php" ]; then
  rm -rf "$dir" && mkdir -p "$dir"
  zip=phpBB-$versione.zip
  curl -sfo "$dir/$zip" "https://download.phpbb.com/pub/release/3.3/$versione/$zip"
  curl -sfo "$dir/$zip.sha256" "https://download.phpbb.com/pub/release/3.3/$versione/$zip.sha256"
  (cd "$dir" && shasum -a 256 -c "$zip.sha256")
  (cd "$dir" && unzip -q "$zip")
  cat > "$dir/install.yml" <<FINE
installer:
    admin: {name: admin, password: admin12345, email: admin@example.com}
    board: {lang: en, name: Forum locale, description: Prova del bridge di Gerbillo}
    database: {dbms: sqlite3, dbhost: $db, dbport: ~, dbuser: ~, dbpasswd: ~, dbname: forum, table_prefix: phpbb_}
    email: {enabled: false, smtp_delivery: ~, smtp_host: ~, smtp_port: ~, smtp_auth: ~, smtp_user: ~, smtp_pass: ~}
    server: {cookie_secure: false, server_protocol: 'http://', force_server_vars: false, server_name: 127.0.0.1, server_port: 8095, script_path: /}
    extensions: []
FINE
  (cd "$php" && php install/phpbbcli.php install "$dir/install.yml" >/dev/null)
  rm -rf "$php/install"
  mkdir -p "$php/ext/gerbillo"
  ln -s "$PWD/ext/gerbillo/bridge" "$php/ext/gerbillo/bridge"
  (cd "$php" && php bin/phpbbcli.php extension:enable gerbillo/bridge >/dev/null)
  # Il nome fisso serve a scripts/locale.sh (forum_cookie); il percorso / è quello di ADR 0008.
  (cd "$php" && php bin/phpbbcli.php config:set cookie_name phpbb3_locale >/dev/null &&
    php bin/phpbbcli.php config:set cookie_path / >/dev/null)
  # user:add della CLI chiede la password a terminale: gli utenti di prova sono copie dell'admin.
  colonne=$(sqlite3 "$db" "SELECT group_concat(name) FROM pragma_table_info('phpbb_users')
    WHERE name NOT IN ('user_id', 'username', 'username_clean', 'user_type', 'user_email', 'group_id')")
  for u in moderatore:4 utente:2; do
    nome=${u%:*} gruppo=${u#*:}
    sqlite3 "$db" "INSERT INTO phpbb_users (username, username_clean, user_type, user_email, group_id, $colonne)
        SELECT '$nome', '$nome', 0, '$nome@example.com', $gruppo, $colonne FROM phpbb_users WHERE user_id = 2;
      INSERT INTO phpbb_user_group (group_id, user_id, user_pending)
        SELECT g, user_id, 0 FROM phpbb_users, (SELECT 2 AS g UNION SELECT $gruppo) WHERE username = '$nome';"
  done
  (cd "$php" && php bin/phpbbcli.php cache:purge >/dev/null)
fi

echo "forum: http://127.0.0.1:8095/ (admin, moderatore, utente; password admin12345)"
exec php -S 127.0.0.1:8095 -t "$php" 2>"$dir/php.log"
