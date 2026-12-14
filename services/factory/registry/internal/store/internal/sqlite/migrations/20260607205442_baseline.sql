-- Create "nodes" table
CREATE TABLE `nodes` (`id` text NULL, `manifest_sha256` text NOT NULL, `seq` integer NULL, `lifecycle` text NOT NULL DEFAULT 'active', `revoked_at` text NULL, PRIMARY KEY (`id`));
-- Create "audit" table
CREATE TABLE `audit` (`id` integer NULL PRIMARY KEY AUTOINCREMENT, `ts` text NOT NULL, `node_id` text NULL, `operator` text NULL, `action` text NOT NULL, `detail` text NOT NULL DEFAULT '');
