-- Disable the enforcement of foreign-keys constraints
PRAGMA foreign_keys = off;
-- Create "new_node_config" table
CREATE TABLE `new_node_config` (`node_id` text NULL, `ports_json` text NOT NULL, `observed_at` text NOT NULL, PRIMARY KEY (`node_id`));
-- Copy rows from old table "node_config" to new temporary table "new_node_config"
INSERT INTO `new_node_config` (`node_id`, `ports_json`, `observed_at`) SELECT `node_id`, `ports_json`, `observed_at` FROM `node_config`;
-- Drop "node_config" table after copying rows
DROP TABLE `node_config`;
-- Rename temporary table "new_node_config" to "node_config"
ALTER TABLE `new_node_config` RENAME TO `node_config`;
-- Create "new_node_desired_config" table
CREATE TABLE `new_node_desired_config` (`node_id` text NULL, `ports_json` text NOT NULL, `updated_at` text NOT NULL, `applied_at` text NOT NULL DEFAULT '', `attempted_at` text NOT NULL DEFAULT '', `last_error` text NOT NULL DEFAULT '', PRIMARY KEY (`node_id`));
-- Copy rows from old table "node_desired_config" to new temporary table "new_node_desired_config"
INSERT INTO `new_node_desired_config` (`node_id`, `ports_json`, `updated_at`, `applied_at`, `attempted_at`, `last_error`) SELECT `node_id`, `ports_json`, `updated_at`, `applied_at`, `attempted_at`, `last_error` FROM `node_desired_config`;
-- Drop "node_desired_config" table after copying rows
DROP TABLE `node_desired_config`;
-- Rename temporary table "new_node_desired_config" to "node_desired_config"
ALTER TABLE `new_node_desired_config` RENAME TO `node_desired_config`;
-- Enable back the enforcement of foreign-keys constraints
PRAGMA foreign_keys = on;
