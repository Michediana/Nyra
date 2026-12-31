<?php
// Eseguito da Nyra con "wp eval-file", senza plugin né tema: un sito rotto si deve
// poter leggere lo stesso. Le opzioni che WP-CLI altera per non caricarli si leggono
// dal database.
global $wpdb, $wp_version, $table_prefix;
require_once ABSPATH . 'wp-admin/includes/plugin.php';
require_once ABSPATH . 'wp-admin/includes/update.php';
$raw = function ($name) use ($wpdb) {
	return maybe_unserialize($wpdb->get_var($wpdb->prepare("SELECT option_value FROM $wpdb->options WHERE option_name = %s", $name)));
};
$text = function ($value) {
	return html_entity_decode(wp_strip_all_tags((string) $value), ENT_QUOTES, 'UTF-8');
};
$active = (array) $raw('active_plugins');
if (is_multisite()) {
	$active = array_merge($active, array_keys((array) get_site_option('active_sitewide_plugins', array())));
}
$updates = get_site_transient('update_plugins');
$automatic = (array) get_site_option('auto_update_plugins', array());
$plugins = array();
foreach (get_plugins() as $file => $data) {
	$next = isset($updates->response[$file]) ? (array) $updates->response[$file] : array();
	$plugins[] = array(
		'slug' => dirname($file) === '.' ? basename($file, '.php') : dirname($file),
		'name' => $text($data['Name']),
		'version' => (string) $data['Version'],
		'active' => in_array($file, $active, true),
		'update' => empty($next['new_version']) ? null : (string) $next['new_version'],
	);
}
$updates = get_site_transient('update_themes');
$stylesheet = $raw('stylesheet');
$template = $raw('template');
$themes = array();
foreach (wp_get_themes(array('errors' => null)) as $slug => $theme) {
	$next = isset($updates->response[$slug]) ? (array) $updates->response[$slug] : array();
	$themes[] = array(
		'slug' => (string) $slug,
		'name' => $text($theme->get('Name')),
		'version' => (string) $theme->get('Version'),
		'active' => $slug === $stylesheet,
		'parent' => $slug === $template && $slug !== $stylesheet,
		'update' => empty($next['new_version']) ? null : (string) $next['new_version'],
	);
}
$core = array('minor' => null, 'major' => null);
$checked = get_site_transient('update_core');
$branch = implode('.', array_slice(explode('.', $wp_version), 0, 2));
foreach (isset($checked->updates) ? (array) $checked->updates : array() as $offer) {
	if (empty($offer->current) || !version_compare($offer->current, $wp_version, '>')) {
		continue;
	}
	$kind = implode('.', array_slice(explode('.', $offer->current), 0, 2)) === $branch ? 'minor' : 'major';
	if ($core[$kind] === null || version_compare($offer->current, $core[$kind], '>')) {
		$core[$kind] = (string) $offer->current;
	}
}
$admins = array();
foreach (get_users(array('role' => 'administrator', 'number' => 50)) as $user) {
	$admins[] = array('id' => (int) $user->ID, 'login' => $user->user_login, 'email' => $user->user_email);
}
$constant = function ($name) {
	return defined($name) ? constant($name) : null;
};
$keys = true;
$seen = array();
foreach (array('AUTH_KEY', 'SECURE_AUTH_KEY', 'LOGGED_IN_KEY', 'NONCE_KEY', 'AUTH_SALT', 'SECURE_AUTH_SALT', 'LOGGED_IN_SALT', 'NONCE_SALT') as $name) {
	$value = (string) $constant($name);
	$keys = $keys && strlen($value) >= 32 && !isset($seen[$value]);
	$seen[$value] = true;
}
$config = file_exists(ABSPATH . 'wp-config.php') ? ABSPATH . 'wp-config.php' : dirname(ABSPATH) . '/wp-config.php';
$pages = array(get_option('home') . '/');
foreach (get_posts(array('post_type' => array('page', 'post', 'product'), 'post_status' => 'publish', 'has_password' => false, 'numberposts' => 4, 'orderby' => 'modified')) as $post) {
	$pages[] = get_permalink($post);
}
echo "\nNYRA_WORDPRESS:" . json_encode(array(
	'version' => $wp_version,
	'title' => $text(get_option('blogname')),
	'url' => (string) get_option('siteurl'),
	'home' => (string) get_option('home'),
	'locale' => get_locale(),
	'multisite' => is_multisite(),
	'core' => $core,
	'plugins' => $plugins,
	'themes' => $themes,
	'admins' => $admins,
	'maintenance' => file_exists(ABSPATH . '.maintenance'),
	'indexing' => (string) get_option('blog_public') !== '0',
	'debug' => array(
		'enabled' => (bool) $constant('WP_DEBUG'),
		'log' => (bool) $constant('WP_DEBUG_LOG'),
		'display' => (bool) $constant('WP_DEBUG_DISPLAY'),
		'scripts' => (bool) $constant('SCRIPT_DEBUG'),
		'queries' => (bool) $constant('SAVEQUERIES'),
	),
	'cronDisabled' => (bool) $constant('DISABLE_WP_CRON'),
	'updaterDisabled' => (bool) $constant('AUTOMATIC_UPDATER_DISABLED'),
	'automaticPlugins' => count($automatic),
	'database' => array('name' => (string) $constant('DB_NAME'), 'host' => (string) $constant('DB_HOST'), 'prefix' => (string) $table_prefix),
	'pages' => array_values(array_unique($pages)),
	'safe' => array(
		'file-edit' => (bool) $constant('DISALLOW_FILE_EDIT') || (bool) $constant('DISALLOW_FILE_MODS'),
		'concat' => $constant('CONCATENATE_SCRIPTS') === false,
		'pingbacks' => get_option('default_ping_status') !== 'open' && !get_option('default_pingback_flag'),
		'permissions' => (fileperms($config) & 0027) === 0 && (fileperms(ABSPATH) & 0002) === 0 && (fileperms(ABSPATH . 'index.php') & 0022) === 0,
		'keys' => $keys,
		'admin-name' => !username_exists('admin') && !username_exists('administrator'),
		'db-prefix' => $table_prefix !== 'wp_',
	),
), JSON_INVALID_UTF8_SUBSTITUTE) . "\n";
