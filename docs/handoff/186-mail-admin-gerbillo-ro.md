# Handoff a progettodighe-server: `gerbillo_ro` legge le mail degli admin

Origine: phante/gerbillo#186 e ADR 0023. Estende `16-utente-mysql-gerbillo-ro.md`. Questo file va
copiato in `progettodighe-server` come ticket (`Status: ready-for-agent`).

## Perché

Gerbillo manda per mail agli admin gli avvisi che non sono urgenti, per esempio il riepilogo
delle copie degli Originali. Gli admin del forum sono gli utenti dei gruppi phpBB che `groups.yaml`
associa al Permesso `admin`. Per trovarli Gerbillo deve leggere i gruppi degli utenti e la loro
mail. Il permesso in più è stato deciso il 29/11/2026.

La query è sola lettura e filtra per gruppo:

```sql
SELECT DISTINCT u.user_email
FROM progettodighe_it_forum.phpbb_user_group g
JOIN progettodighe_it_forum.phpbb_users u ON u.user_id = g.user_id
WHERE g.user_pending = 0 AND u.user_type IN (0, 3) AND g.group_id IN (…)
```

## Cosa fare

Aggiungi a `gerbillo_ro@localhost`, nello stesso playbook e sempre per colonna, solo:

| database | tabella | colonne in `SELECT` |
|---|---|---|
| `progettodighe_it_forum` | `phpbb_users` | `user_email, user_type` (oltre a `user_id, username`) |
| `progettodighe_it_forum` | `phpbb_user_group` | `user_id, group_id, user_pending` |

Il limite è noto: i permessi MySQL per colonna non filtrano le righe. Con `user_email`,
`gerbillo_ro` può leggere la mail di ogni iscritto, non solo degli admin. Le altre colonne di
`phpbb_users` restano illeggibili.

## Fatto quando

- Il playbook resta idempotente: la seconda esecuzione dà `changed=0`.
- Con `gerbillo_ro` la query qui sopra funziona, con `g.group_id IN (5)`.
- `SELECT user_password FROM progettodighe_it_forum.phpbb_users LIMIT 1` fallisce ancora con `ERROR 1143`.

## Cosa restituire a Gerbillo

Commenta phante/gerbillo#186 con il commit del playbook e l'output di `SHOW GRANTS`.
