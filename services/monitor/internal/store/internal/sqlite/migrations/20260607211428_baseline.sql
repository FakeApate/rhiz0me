-- Create "nodes" table
CREATE TABLE `nodes` (`id` text NULL, `onion_url` text NOT NULL, `mgmt_port` integer NOT NULL DEFAULT 0, `control_path` text NOT NULL, `manifest_sha256` text NOT NULL, `binary_sha256` text NOT NULL, `contract_version` integer NOT NULL, `lifecycle` text NOT NULL, `minted_at` text NOT NULL, `revoked_at` text NOT NULL DEFAULT '', `profile` text NOT NULL DEFAULT '', `arch` text NOT NULL DEFAULT '', `platform` text NOT NULL DEFAULT '', `synced_at` text NOT NULL, PRIMARY KEY (`id`));
-- Create "sync_state" table
CREATE TABLE `sync_state` (`id` integer NULL, `cursor` integer NOT NULL DEFAULT 0, `last_sync_at` text NOT NULL DEFAULT '', `last_error` text NOT NULL DEFAULT '', PRIMARY KEY (`id`), CHECK (id = 1));
-- Create "health_samples" table
CREATE TABLE `health_samples` (`node_id` text NOT NULL, `checked_at` text NOT NULL, `reachable` integer NOT NULL, `rtt_ms` integer NOT NULL, `detail` text NOT NULL);
-- Create index "idx_health_node" to table: "health_samples"
CREATE INDEX `idx_health_node` ON `health_samples` (`node_id`);
-- Create "node_config" table
CREATE TABLE `node_config` (`node_id` text NULL, `ports_json` text NOT NULL, `inventory_json` text NOT NULL DEFAULT '[]', `observed_at` text NOT NULL, PRIMARY KEY (`node_id`));
-- Create "node_desired_config" table
CREATE TABLE `node_desired_config` (`node_id` text NULL, `ports_json` text NOT NULL, `inventory_json` text NOT NULL DEFAULT '[]', `updated_at` text NOT NULL, `applied_at` text NOT NULL DEFAULT '', `attempted_at` text NOT NULL DEFAULT '', `last_error` text NOT NULL DEFAULT '', PRIMARY KEY (`node_id`));
-- Create "node_sysinfo" table
CREATE TABLE `node_sysinfo` (`node_id` text NULL, `sysinfo_json` text NOT NULL, `observed_at` text NOT NULL, PRIMARY KEY (`node_id`));
-- Create "events" table
CREATE TABLE `events` (`id` integer NULL PRIMARY KEY AUTOINCREMENT, `ts` text NOT NULL, `type` text NOT NULL, `node_id` text NOT NULL DEFAULT '', `severity` text NOT NULL, `message` text NOT NULL, `data` text NOT NULL DEFAULT '');
-- Create index "idx_events_node" to table: "events"
CREATE INDEX `idx_events_node` ON `events` (`node_id`);
-- Create "builds" table
CREATE TABLE `builds` (`job_id` text NULL, `node_id` text NOT NULL, `state` text NOT NULL, `started_at` text NOT NULL, `finished_at` text NOT NULL DEFAULT '', `error` text NOT NULL DEFAULT '', PRIMARY KEY (`job_id`));
