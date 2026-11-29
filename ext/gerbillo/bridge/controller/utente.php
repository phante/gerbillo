<?php
/**
 * Controller del bridge (ADR 0008, ADR 0022): risponde al Backend
 * {v, authenticated, user_id, username, group_ids, email}. Dalla versione 2 i gruppi sono i
 * group_id, non i nomi: un gruppo del forum si può rinominare.
 * Solo da 127.0.0.1.
 *
 * Non usa $user->data. Il Backend chiama da 127.0.0.1, quindi session_begin() di app.php non
 * riconosce la sessione del browser, che ha un altro IP e un altro user agent, e apre una
 * sessione da ospite. Il controller legge la sessione del cookie _sid dalla tabella, senza
 * crearne né aggiornarne nessuna.
 */

namespace gerbillo\bridge\controller;

use Symfony\Component\HttpFoundation\JsonResponse;

class utente
{
	const VERSIONE = 2;

	protected $config;
	protected $db;
	protected $request;
	protected $user;

	public function __construct($config, $db, $request, $user)
	{
		$this->config = $config;
		$this->db = $db;
		$this->request = $request;
		$this->user = $user;
	}

	public function handle()
	{
		if ($this->request->server('REMOTE_ADDR') !== '127.0.0.1')
		{
			return new JsonResponse(['errore' => 'solo da 127.0.0.1'], 403);
		}

		$utente = $this->utente_della_sessione();
		if ($utente === null)
		{
			return new JsonResponse(['v' => self::VERSIONE, 'authenticated' => false, 'user_id' => ANONYMOUS, 'username' => '', 'group_ids' => [], 'email' => '']);
		}

		return new JsonResponse([
			'v'				=> self::VERSIONE,
			'authenticated'	=> true,
			'user_id'		=> (int) $utente['user_id'],
			'username'		=> $utente['username'],
			'group_ids'		=> $this->gruppi((int) $utente['user_id']),
			'email'			=> $utente['user_email'],
		]);
	}

	/**
	 * Chiude la sessione del forum di chi esce dal Backend, che poi torna alla Gallery: il logout
	 * di phpBB (ucp.php?mode=logout) porterebbe sempre alla home del forum. Il Backend manda sid e
	 * chiave del «ricordami» (k) nel corpo, non come cookie: con _k, session_begin() di app.php
	 * rigenererebbe la chiave. Cancella la sessione e la sua chiave, come session_kill(); i cookie
	 * del browser restano, ma non valgono più. Solo da 127.0.0.1.
	 */
	public function esci()
	{
		if ($this->request->server('REMOTE_ADDR') !== '127.0.0.1')
		{
			return new JsonResponse(['errore' => 'solo da 127.0.0.1'], 403);
		}

		$sid = $this->request->variable('sid', '', false, \phpbb\request\request_interface::POST);
		$k = $this->request->variable('k', '', false, \phpbb\request\request_interface::POST);
		if ($sid === '')
		{
			return new JsonResponse(['v' => self::VERSIONE, 'uscito' => false]);
		}

		$sql = 'SELECT session_user_id
			FROM ' . SESSIONS_TABLE . "
			WHERE session_id = '" . $this->db->sql_escape($sid) . "'";
		$result = $this->db->sql_query($sql);
		$riga = $this->db->sql_fetchrow($result);
		$this->db->sql_freeresult($result);
		if (!$riga)
		{
			return new JsonResponse(['v' => self::VERSIONE, 'uscito' => false]);
		}

		$this->db->sql_query('DELETE FROM ' . SESSIONS_TABLE . " WHERE session_id = '" . $this->db->sql_escape($sid) . "'");
		// La chiave del «ricordami» è salvata come md5, legata all'utente: solo quella di questa sessione.
		if ($k !== '' && (int) $riga['session_user_id'] !== ANONYMOUS)
		{
			$this->db->sql_query('DELETE FROM ' . SESSIONS_KEYS_TABLE . '
				WHERE user_id = ' . (int) $riga['session_user_id'] . "
					AND key_id = '" . $this->db->sql_escape(md5($k)) . "'");
		}
		return new JsonResponse(['v' => self::VERSIONE, 'uscito' => true]);
	}

	/**
	 * L'utente della sessione del cookie _sid, se la sessione è valida con le regole di
	 * session_begin(), esclusi IP e user agent. Altrimenti null.
	 */
	protected function utente_della_sessione()
	{
		$sid = $this->request->variable($this->config['cookie_name'] . '_sid', '', false, \phpbb\request\request_interface::COOKIE);
		if ($sid === '')
		{
			return null;
		}

		$sql = 'SELECT s.session_time, s.session_autologin, u.user_id, u.username, u.user_email, u.user_type
			FROM ' . SESSIONS_TABLE . ' s
			JOIN ' . USERS_TABLE . " u ON u.user_id = s.session_user_id
			WHERE s.session_id = '" . $this->db->sql_escape($sid) . "'";
		$result = $this->db->sql_query($sql);
		$riga = $this->db->sql_fetchrow($result);
		$this->db->sql_freeresult($result);

		if (!$riga || (int) $riga['user_id'] === ANONYMOUS || !in_array((int) $riga['user_type'], [USER_NORMAL, USER_FOUNDER], true))
		{
			return null;
		}
		if ($this->scaduta($riga) || $this->user->check_ban((int) $riga['user_id'], false, false, true))
		{
			return null;
		}
		return $riga;
	}

	protected function scaduta(array $riga)
	{
		$ora = time();
		if (!$riga['session_autologin'])
		{
			return $riga['session_time'] < $ora - ($this->config['session_length'] + 60);
		}
		return !$this->config['allow_autologin']
			|| ($this->config['max_autologin_time'] && $riga['session_time'] < $ora - (86400 * (int) $this->config['max_autologin_time']) + 60);
	}

	protected function gruppi($user_id)
	{
		$sql = 'SELECT ug.group_id
			FROM ' . USER_GROUP_TABLE . ' ug
			WHERE ug.user_id = ' . (int) $user_id . '
				AND ug.user_pending = 0';
		$result = $this->db->sql_query($sql);
		$gruppi = [];
		while ($riga = $this->db->sql_fetchrow($result))
		{
			$gruppi[] = (int) $riga['group_id'];
		}
		$this->db->sql_freeresult($result);
		return $gruppi;
	}
}
