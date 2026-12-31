<?php
// Eseguito da Nyra nella cartella del progetto: job in attesa e falliti in JSON.
[, $names, $limit] = $argv;
$out = ['pending' => [], 'total' => 0, 'jobs' => []];
try {
    require 'vendor/autoload.php';
    $app = require 'bootstrap/app.php';
    $app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

    $connection = $app['config']->get('queue.default');
    $default = $app['config']->get("queue.connections.$connection.queue") ?: 'default';
    foreach ($names === '' ? [$default] : explode(',', $names) as $name) {
        try {
            $size = (int) $app['queue']->connection()->size($name);
        } catch (Throwable $e) {
            $size = -1;
        }
        $out['pending'][] = ['queue' => $name, 'size' => $size];
    }

    $failed = array_values((array) $app['queue.failer']->all());
    $out['total'] = count($failed);
    foreach (array_slice($failed, 0, (int) $limit) as $job) {
        $job = (object) $job;
        $payload = json_decode($job->payload ?? '', true);
        $error = strtok((string) ($job->exception ?? ''), "\n");
        $out['jobs'][] = [
            'id' => (string) $job->id,
            'name' => (string) ($payload['displayName'] ?? $payload['job'] ?? '?'),
            'connection' => (string) ($job->connection ?? ''),
            'queue' => (string) ($job->queue ?? ''),
            'failedAt' => (string) ($job->failed_at ?? ''),
            'error' => substr((string) $error, 0, 500),
        ];
    }
} catch (Throwable $e) {
    $out['problem'] = substr($e->getMessage(), 0, 500);
}
echo "\x1eNYRA", json_encode($out, JSON_INVALID_UTF8_SUBSTITUTE), "\n";
