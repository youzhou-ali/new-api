-- New API (65c71ca3) | MySQL 8.0 | 39 tables
-- Generated from an empty utf8mb4_bin database using the application's GORM migrator.
-- Keep microseconds when importing PostgreSQL timestamps. Run once in a new database.
USE `cube_relay_prod`;

CREATE TABLE `abilities` (
  `group` varchar(64) COLLATE utf8mb4_bin NOT NULL,
  `model` varchar(255) COLLATE utf8mb4_bin NOT NULL,
  `channel_id` bigint NOT NULL,
  `enabled` tinyint(1) DEFAULT NULL,
  `priority` bigint DEFAULT '0',
  `weight` bigint unsigned DEFAULT '0',
  `tag` varchar(191) COLLATE utf8mb4_bin DEFAULT NULL,
  PRIMARY KEY (`group`,`model`,`channel_id`),
  KEY `idx_abilities_channel_id` (`channel_id`),
  KEY `idx_abilities_priority` (`priority`),
  KEY `idx_abilities_weight` (`weight`),
  KEY `idx_abilities_tag` (`tag`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `audit_logs` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `event_id` varchar(64) COLLATE utf8mb4_bin DEFAULT NULL,
  `user_id` bigint DEFAULT NULL,
  `username` varchar(64) COLLATE utf8mb4_bin DEFAULT NULL,
  `actor_role` bigint DEFAULT NULL,
  `created_at` bigint DEFAULT NULL,
  `category` varchar(24) COLLATE utf8mb4_bin DEFAULT NULL,
  `action` varchar(128) COLLATE utf8mb4_bin DEFAULT NULL,
  `token_ref` varchar(64) COLLATE utf8mb4_bin DEFAULT NULL,
  `auth_method` varchar(24) COLLATE utf8mb4_bin DEFAULT NULL,
  `ip` varchar(64) COLLATE utf8mb4_bin DEFAULT NULL,
  `user_agent` varchar(512) COLLATE utf8mb4_bin DEFAULT NULL,
  `method` varchar(16) COLLATE utf8mb4_bin DEFAULT NULL,
  `route` varchar(255) COLLATE utf8mb4_bin DEFAULT NULL,
  `status` bigint DEFAULT NULL,
  `success` tinyint(1) DEFAULT NULL,
  `request_id` varchar(64) COLLATE utf8mb4_bin DEFAULT NULL,
  `content` text COLLATE utf8mb4_bin,
  `other` json DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_audit_logs_event_id` (`event_id`),
  KEY `idx_audit_time_event` (`created_at`,`event_id`),
  KEY `idx_audit_user_time` (`user_id`,`created_at`),
  KEY `idx_audit_logs_username` (`username`),
  KEY `idx_audit_token_time` (`token_ref`,`created_at`),
  KEY `idx_audit_logs_created_at` (`created_at`),
  KEY `idx_audit_logs_category` (`category`),
  KEY `idx_audit_logs_request_id` (`request_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `auth_flows` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `token_hash` char(64) COLLATE utf8mb4_bin NOT NULL,
  `purpose` varchar(32) COLLATE utf8mb4_bin NOT NULL,
  `provider` varchar(64) COLLATE utf8mb4_bin DEFAULT NULL,
  `intent` varchar(16) COLLATE utf8mb4_bin DEFAULT NULL,
  `user_id` bigint DEFAULT NULL,
  `session_id` varchar(64) COLLATE utf8mb4_bin DEFAULT NULL,
  `payload` text COLLATE utf8mb4_bin,
  `created_at` datetime(6) DEFAULT NULL,
  `expires_at` datetime(6) NOT NULL,
  `consumed_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_auth_flows_token_hash` (`token_hash`),
  KEY `idx_auth_flow_purpose_expiry` (`purpose`,`expires_at`),
  KEY `idx_auth_flows_user_id` (`user_id`),
  KEY `idx_auth_flows_session_id` (`session_id`),
  KEY `idx_auth_flows_consumed_at` (`consumed_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `authz_roles` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `key` varchar(64) COLLATE utf8mb4_bin NOT NULL,
  `name` varchar(100) COLLATE utf8mb4_bin NOT NULL,
  `description` text COLLATE utf8mb4_bin,
  `built_in` tinyint(1) DEFAULT NULL,
  `enabled` tinyint(1) DEFAULT NULL,
  `sort` bigint DEFAULT NULL,
  `created_at` bigint DEFAULT NULL,
  `updated_at` bigint DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_authz_roles_key` (`key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `casbin_rule` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `ptype` varchar(100) COLLATE utf8mb4_bin DEFAULT NULL,
  `v0` varchar(100) COLLATE utf8mb4_bin DEFAULT NULL,
  `v1` varchar(100) COLLATE utf8mb4_bin DEFAULT NULL,
  `v2` varchar(100) COLLATE utf8mb4_bin DEFAULT NULL,
  `v3` varchar(100) COLLATE utf8mb4_bin DEFAULT NULL,
  `v4` varchar(100) COLLATE utf8mb4_bin DEFAULT NULL,
  `v5` varchar(100) COLLATE utf8mb4_bin DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_casbin_rule_unique` (`ptype`,`v0`,`v1`,`v2`,`v3`,`v4`,`v5`),
  KEY `idx_casbin_rule` (`ptype`,`v0`,`v1`,`v2`,`v3`,`v4`,`v5`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `channels` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `type` bigint DEFAULT '0',
  `key` longtext COLLATE utf8mb4_bin NOT NULL,
  `open_ai_organization` longtext COLLATE utf8mb4_bin,
  `test_model` longtext COLLATE utf8mb4_bin,
  `status` bigint DEFAULT '1',
  `name` varchar(191) COLLATE utf8mb4_bin DEFAULT NULL,
  `weight` bigint unsigned DEFAULT '0',
  `created_time` bigint DEFAULT NULL,
  `test_time` bigint DEFAULT NULL,
  `response_time` bigint DEFAULT NULL,
  `base_url` varchar(191) COLLATE utf8mb4_bin DEFAULT '',
  `other` longtext COLLATE utf8mb4_bin,
  `balance` double DEFAULT NULL,
  `balance_updated_time` bigint DEFAULT NULL,
  `models` longtext COLLATE utf8mb4_bin,
  `group` varchar(64) COLLATE utf8mb4_bin DEFAULT 'default',
  `used_quota` bigint DEFAULT '0',
  `model_mapping` text COLLATE utf8mb4_bin,
  `status_code_mapping` varchar(1024) COLLATE utf8mb4_bin DEFAULT '',
  `priority` bigint DEFAULT '0',
  `auto_ban` bigint DEFAULT '1',
  `other_info` longtext COLLATE utf8mb4_bin,
  `tag` varchar(191) COLLATE utf8mb4_bin DEFAULT NULL,
  `setting` text COLLATE utf8mb4_bin,
  `param_override` text COLLATE utf8mb4_bin,
  `header_override` text COLLATE utf8mb4_bin,
  `remark` varchar(255) COLLATE utf8mb4_bin DEFAULT NULL,
  `channel_info` json DEFAULT NULL,
  `settings` longtext COLLATE utf8mb4_bin,
  PRIMARY KEY (`id`),
  KEY `idx_channels_name` (`name`),
  KEY `idx_channels_tag` (`tag`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `checkins` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `user_id` bigint NOT NULL,
  `checkin_date` varchar(10) COLLATE utf8mb4_bin NOT NULL,
  `quota_awarded` bigint NOT NULL,
  `created_at` bigint DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_user_checkin_date` (`user_id`,`checkin_date`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `custom_oauth_providers` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `name` varchar(64) COLLATE utf8mb4_bin NOT NULL,
  `slug` varchar(64) COLLATE utf8mb4_bin NOT NULL,
  `icon` varchar(128) COLLATE utf8mb4_bin DEFAULT '',
  `enabled` tinyint(1) DEFAULT '0',
  `client_id` varchar(256) COLLATE utf8mb4_bin DEFAULT NULL,
  `client_secret` varchar(512) COLLATE utf8mb4_bin DEFAULT NULL,
  `authorization_endpoint` varchar(512) COLLATE utf8mb4_bin DEFAULT NULL,
  `token_endpoint` varchar(512) COLLATE utf8mb4_bin DEFAULT NULL,
  `user_info_endpoint` varchar(512) COLLATE utf8mb4_bin DEFAULT NULL,
  `scopes` varchar(256) COLLATE utf8mb4_bin DEFAULT 'openid profile email',
  `user_id_field` varchar(128) COLLATE utf8mb4_bin DEFAULT 'sub',
  `username_field` varchar(128) COLLATE utf8mb4_bin DEFAULT 'preferred_username',
  `display_name_field` varchar(128) COLLATE utf8mb4_bin DEFAULT 'name',
  `email_field` varchar(128) COLLATE utf8mb4_bin DEFAULT 'email',
  `well_known` varchar(512) COLLATE utf8mb4_bin DEFAULT NULL,
  `auth_style` bigint DEFAULT '0',
  `access_policy` text COLLATE utf8mb4_bin,
  `access_denied_message` varchar(512) COLLATE utf8mb4_bin DEFAULT NULL,
  `created_at` datetime(6) DEFAULT NULL,
  `updated_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_custom_oauth_providers_slug` (`slug`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `external_identity_claims` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `provider` varchar(32) COLLATE utf8mb4_bin NOT NULL,
  `subject` varchar(128) COLLATE utf8mb4_bin NOT NULL,
  `user_id` bigint NOT NULL,
  `created_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_external_identity_subject` (`provider`,`subject`),
  UNIQUE KEY `idx_external_identity_user` (`provider`,`user_id`),
  KEY `idx_external_identity_claims_user_id` (`user_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `login_encryption_keys` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `slot` varchar(32) COLLATE utf8mb4_bin NOT NULL,
  `private_key_pem` text COLLATE utf8mb4_bin NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_login_encryption_keys_slot` (`slot`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `logs` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `user_id` bigint DEFAULT NULL,
  `created_at` bigint DEFAULT NULL,
  `type` bigint DEFAULT NULL,
  `content` longtext COLLATE utf8mb4_bin,
  `username` varchar(191) COLLATE utf8mb4_bin DEFAULT '',
  `token_name` varchar(191) COLLATE utf8mb4_bin DEFAULT '',
  `model_name` varchar(191) COLLATE utf8mb4_bin DEFAULT '',
  `quota` bigint DEFAULT '0',
  `prompt_tokens` bigint DEFAULT '0',
  `completion_tokens` bigint DEFAULT '0',
  `use_time` bigint DEFAULT '0',
  `is_stream` tinyint(1) DEFAULT NULL,
  `channel_id` bigint DEFAULT NULL,
  `channel_name` longtext COLLATE utf8mb4_bin,
  `token_id` bigint DEFAULT '0',
  `group` varchar(191) COLLATE utf8mb4_bin DEFAULT NULL,
  `ip` varchar(191) COLLATE utf8mb4_bin DEFAULT '',
  `request_id` varchar(64) COLLATE utf8mb4_bin DEFAULT '',
  `upstream_request_id` varchar(128) COLLATE utf8mb4_bin DEFAULT '',
  `usage_tag` varchar(64) COLLATE utf8mb4_bin DEFAULT '',
  `usage_ref` varchar(64) COLLATE utf8mb4_bin DEFAULT '',
  `other` longtext COLLATE utf8mb4_bin,
  PRIMARY KEY (`id`),
  KEY `idx_created_at_id` (`created_at`,`id`),
  KEY `idx_user_id_id` (`user_id`,`id`),
  KEY `idx_logs_channel_id` (`channel_id`),
  KEY `idx_logs_usage_tag` (`usage_tag`),
  KEY `idx_logs_token_name` (`token_name`),
  KEY `idx_logs_model_name` (`model_name`),
  KEY `idx_logs_token_id` (`token_id`),
  KEY `idx_logs_group` (`group`),
  KEY `idx_logs_upstream_request_id` (`upstream_request_id`),
  KEY `idx_created_at_type` (`created_at`,`type`),
  KEY `idx_logs_username` (`username`),
  KEY `index_username_model_name` (`model_name`,`username`),
  KEY `idx_logs_user_id` (`user_id`),
  KEY `idx_logs_usage_tag_created_at` (`usage_tag`,`created_at`),
  KEY `idx_logs_ip` (`ip`),
  KEY `idx_logs_request_id` (`request_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `midjourneys` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `code` bigint DEFAULT NULL,
  `user_id` bigint DEFAULT NULL,
  `action` varchar(40) COLLATE utf8mb4_bin DEFAULT NULL,
  `mj_id` varchar(191) COLLATE utf8mb4_bin DEFAULT NULL,
  `prompt` longtext COLLATE utf8mb4_bin,
  `prompt_en` longtext COLLATE utf8mb4_bin,
  `description` longtext COLLATE utf8mb4_bin,
  `state` longtext COLLATE utf8mb4_bin,
  `submit_time` bigint DEFAULT NULL,
  `start_time` bigint DEFAULT NULL,
  `finish_time` bigint DEFAULT NULL,
  `image_url` longtext COLLATE utf8mb4_bin,
  `video_url` longtext COLLATE utf8mb4_bin,
  `video_urls` longtext COLLATE utf8mb4_bin,
  `status` varchar(20) COLLATE utf8mb4_bin DEFAULT NULL,
  `progress` varchar(30) COLLATE utf8mb4_bin DEFAULT NULL,
  `fail_reason` longtext COLLATE utf8mb4_bin,
  `channel_id` bigint DEFAULT NULL,
  `quota` bigint DEFAULT NULL,
  `buttons` longtext COLLATE utf8mb4_bin,
  `properties` longtext COLLATE utf8mb4_bin,
  `token_id` bigint DEFAULT '0',
  `billing_channel_id` bigint DEFAULT '0',
  PRIMARY KEY (`id`),
  KEY `idx_midjourneys_start_time` (`start_time`),
  KEY `idx_midjourneys_finish_time` (`finish_time`),
  KEY `idx_midjourneys_status` (`status`),
  KEY `idx_midjourneys_progress` (`progress`),
  KEY `idx_midjourneys_user_id` (`user_id`),
  KEY `idx_midjourneys_action` (`action`),
  KEY `idx_midjourneys_mj_id` (`mj_id`),
  KEY `idx_midjourneys_submit_time` (`submit_time`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `models` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `model_name` varchar(128) COLLATE utf8mb4_bin NOT NULL,
  `description` text COLLATE utf8mb4_bin,
  `icon` varchar(128) COLLATE utf8mb4_bin DEFAULT NULL,
  `tags` varchar(255) COLLATE utf8mb4_bin DEFAULT NULL,
  `vendor_id` bigint DEFAULT NULL,
  `endpoints` text COLLATE utf8mb4_bin,
  `status` bigint DEFAULT '1',
  `sync_official` bigint DEFAULT '1',
  `created_time` bigint DEFAULT NULL,
  `updated_time` bigint DEFAULT NULL,
  `deleted_at` datetime(6) DEFAULT NULL,
  `name_rule` bigint DEFAULT '0',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_model_name_delete_at` (`model_name`,`deleted_at`),
  KEY `idx_models_deleted_at` (`deleted_at`),
  KEY `idx_models_vendor_id` (`vendor_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `options` (
  `key` varchar(191) COLLATE utf8mb4_bin NOT NULL,
  `value` longtext COLLATE utf8mb4_bin,
  PRIMARY KEY (`key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `passkey_credentials` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `user_id` bigint NOT NULL,
  `rp_id` varchar(253) COLLATE utf8mb4_bin DEFAULT NULL,
  `credential_id` varchar(512) COLLATE utf8mb4_bin NOT NULL,
  `public_key` text COLLATE utf8mb4_bin NOT NULL,
  `attestation_type` varchar(255) COLLATE utf8mb4_bin DEFAULT NULL,
  `aa_guid` varchar(512) COLLATE utf8mb4_bin DEFAULT NULL,
  `sign_count` int unsigned DEFAULT '0',
  `clone_warning` tinyint(1) DEFAULT NULL,
  `user_present` tinyint(1) DEFAULT NULL,
  `user_verified` tinyint(1) DEFAULT NULL,
  `backup_eligible` tinyint(1) DEFAULT NULL,
  `backup_state` tinyint(1) DEFAULT NULL,
  `transports` text COLLATE utf8mb4_bin,
  `attachment` varchar(32) COLLATE utf8mb4_bin DEFAULT NULL,
  `last_used_at` datetime(6) DEFAULT NULL,
  `created_at` datetime(6) DEFAULT NULL,
  `updated_at` datetime(6) DEFAULT NULL,
  `deleted_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_passkey_credentials_credential_id` (`credential_id`),
  UNIQUE KEY `idx_passkey_credentials_user_id` (`user_id`),
  KEY `idx_passkey_credentials_deleted_at` (`deleted_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `perf_metrics` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `model_name` varchar(128) COLLATE utf8mb4_bin DEFAULT NULL,
  `group` varchar(64) COLLATE utf8mb4_bin DEFAULT NULL,
  `bucket_ts` bigint DEFAULT NULL,
  `request_count` bigint DEFAULT '0',
  `success_count` bigint DEFAULT '0',
  `total_latency_ms` bigint DEFAULT '0',
  `ttft_sum_ms` bigint DEFAULT '0',
  `ttft_count` bigint DEFAULT '0',
  `output_tokens` bigint DEFAULT '0',
  `generation_ms` bigint DEFAULT '0',
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_perf_model_group_bucket` (`model_name`,`group`,`bucket_ts`),
  KEY `idx_perf_bucket_ts` (`bucket_ts`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `prefill_groups` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `name` varchar(64) COLLATE utf8mb4_bin NOT NULL,
  `type` varchar(32) COLLATE utf8mb4_bin NOT NULL,
  `items` json DEFAULT NULL,
  `description` varchar(255) COLLATE utf8mb4_bin DEFAULT NULL,
  `created_time` bigint DEFAULT NULL,
  `updated_time` bigint DEFAULT NULL,
  `deleted_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_prefill_name` (`name`),
  KEY `idx_prefill_groups_type` (`type`),
  KEY `idx_prefill_groups_deleted_at` (`deleted_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `quota_data` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `user_id` bigint DEFAULT NULL,
  `username` varchar(64) COLLATE utf8mb4_bin DEFAULT '',
  `model_name` varchar(64) COLLATE utf8mb4_bin DEFAULT '',
  `created_at` bigint DEFAULT NULL,
  `use_group` varchar(64) COLLATE utf8mb4_bin DEFAULT '',
  `token_id` bigint DEFAULT '0',
  `channel_id` bigint DEFAULT '0',
  `node_name` varchar(64) COLLATE utf8mb4_bin DEFAULT '',
  `token_used` bigint DEFAULT '0',
  `count` bigint DEFAULT '0',
  `quota` bigint DEFAULT '0',
  `cache_read_tokens` bigint DEFAULT '0',
  `cache_creation_tokens` bigint DEFAULT '0',
  PRIMARY KEY (`id`),
  KEY `idx_quota_data_user_id` (`user_id`),
  KEY `idx_qdt_model_user_name` (`model_name`,`username`),
  KEY `idx_qdt_created_at` (`created_at`),
  KEY `idx_quota_data_use_group` (`use_group`),
  KEY `idx_quota_data_token_id` (`token_id`),
  KEY `idx_quota_data_channel_id` (`channel_id`),
  KEY `idx_quota_data_node_name` (`node_name`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `redemptions` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `user_id` bigint DEFAULT NULL,
  `key` char(32) COLLATE utf8mb4_bin DEFAULT NULL,
  `status` bigint DEFAULT '1',
  `name` varchar(191) COLLATE utf8mb4_bin DEFAULT NULL,
  `quota` bigint DEFAULT '100',
  `created_time` bigint DEFAULT NULL,
  `redeemed_time` bigint DEFAULT NULL,
  `used_user_id` bigint DEFAULT NULL,
  `deleted_at` datetime(6) DEFAULT NULL,
  `expired_time` bigint DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_redemptions_key` (`key`),
  KEY `idx_redemptions_name` (`name`),
  KEY `idx_redemptions_deleted_at` (`deleted_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `setups` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `version` varchar(50) COLLATE utf8mb4_bin NOT NULL,
  `initialized_at` bigint NOT NULL,
  PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `subscription_orders` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `user_id` bigint DEFAULT NULL,
  `plan_id` bigint DEFAULT NULL,
  `money` double DEFAULT NULL,
  `trade_no` varchar(255) COLLATE utf8mb4_bin DEFAULT NULL,
  `payment_method` varchar(50) COLLATE utf8mb4_bin DEFAULT NULL,
  `payment_provider` varchar(50) COLLATE utf8mb4_bin DEFAULT '',
  `status` longtext COLLATE utf8mb4_bin,
  `create_time` bigint DEFAULT NULL,
  `complete_time` bigint DEFAULT NULL,
  `provider_payload` text COLLATE utf8mb4_bin,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uni_subscription_orders_trade_no` (`trade_no`),
  KEY `idx_subscription_orders_user_id` (`user_id`),
  KEY `idx_subscription_orders_plan_id` (`plan_id`),
  KEY `idx_subscription_orders_trade_no` (`trade_no`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `subscription_plans` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `title` varchar(128) COLLATE utf8mb4_bin NOT NULL,
  `subtitle` varchar(255) COLLATE utf8mb4_bin DEFAULT '',
  `price_amount` decimal(10,6) NOT NULL DEFAULT '0.000000',
  `currency` varchar(8) COLLATE utf8mb4_bin NOT NULL DEFAULT 'USD',
  `duration_unit` varchar(16) COLLATE utf8mb4_bin NOT NULL DEFAULT 'month',
  `duration_value` bigint NOT NULL DEFAULT '1',
  `custom_seconds` bigint NOT NULL DEFAULT '0',
  `enabled` tinyint(1) DEFAULT '1',
  `sort_order` bigint DEFAULT '0',
  `allow_balance_pay` tinyint(1) DEFAULT NULL,
  `allow_wallet_overflow` tinyint(1) DEFAULT NULL,
  `stripe_price_id` varchar(128) COLLATE utf8mb4_bin DEFAULT '',
  `creem_product_id` varchar(128) COLLATE utf8mb4_bin DEFAULT '',
  `waffo_pancake_product_id` varchar(128) COLLATE utf8mb4_bin DEFAULT '',
  `max_purchase_per_user` bigint DEFAULT '0',
  `upgrade_group` varchar(64) COLLATE utf8mb4_bin DEFAULT '',
  `downgrade_group` varchar(64) COLLATE utf8mb4_bin DEFAULT '',
  `total_amount` bigint NOT NULL DEFAULT '0',
  `quota_reset_period` varchar(16) COLLATE utf8mb4_bin DEFAULT 'never',
  `quota_reset_custom_seconds` bigint DEFAULT '0',
  `created_at` bigint DEFAULT NULL,
  `updated_at` bigint DEFAULT NULL,
  PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `subscription_pre_consume_records` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `request_id` varchar(64) COLLATE utf8mb4_bin DEFAULT NULL,
  `user_id` bigint DEFAULT NULL,
  `user_subscription_id` bigint DEFAULT NULL,
  `pre_consumed` bigint NOT NULL DEFAULT '0',
  `status` varchar(32) COLLATE utf8mb4_bin DEFAULT NULL,
  `created_at` bigint DEFAULT NULL,
  `updated_at` bigint DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_subscription_pre_consume_records_request_id` (`request_id`),
  KEY `idx_subscription_pre_consume_records_user_id` (`user_id`),
  KEY `idx_subscription_pre_consume_records_user_subscription_id` (`user_subscription_id`),
  KEY `idx_subscription_pre_consume_records_status` (`status`),
  KEY `idx_subscription_pre_consume_records_updated_at` (`updated_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `system_instances` (
  `node_name` varchar(128) COLLATE utf8mb4_bin NOT NULL,
  `info` text COLLATE utf8mb4_bin,
  `started_at` bigint DEFAULT NULL,
  `last_seen_at` bigint DEFAULT NULL,
  `created_at` bigint DEFAULT NULL,
  `updated_at` bigint DEFAULT NULL,
  PRIMARY KEY (`node_name`),
  KEY `idx_system_instances_last_seen_at` (`last_seen_at`),
  KEY `idx_system_instances_created_at` (`created_at`),
  KEY `idx_system_instances_updated_at` (`updated_at`),
  KEY `idx_system_instances_started_at` (`started_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `system_task_locks` (
  `type` varchar(64) COLLATE utf8mb4_bin NOT NULL,
  `task_id` varchar(64) COLLATE utf8mb4_bin DEFAULT NULL,
  `locked_by` varchar(128) COLLATE utf8mb4_bin DEFAULT NULL,
  `locked_until` bigint DEFAULT NULL,
  `updated_at` bigint DEFAULT NULL,
  PRIMARY KEY (`type`),
  KEY `idx_system_task_locks_task_id` (`task_id`),
  KEY `idx_system_task_locks_locked_by` (`locked_by`),
  KEY `idx_system_task_locks_locked_until` (`locked_until`),
  KEY `idx_system_task_locks_updated_at` (`updated_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `system_tasks` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `task_id` varchar(64) COLLATE utf8mb4_bin DEFAULT NULL,
  `type` varchar(64) COLLATE utf8mb4_bin DEFAULT NULL,
  `status` varchar(32) COLLATE utf8mb4_bin DEFAULT NULL,
  `active_key` varchar(64) COLLATE utf8mb4_bin DEFAULT NULL,
  `payload` text COLLATE utf8mb4_bin,
  `state` text COLLATE utf8mb4_bin,
  `result` text COLLATE utf8mb4_bin,
  `error` text COLLATE utf8mb4_bin,
  `locked_by` varchar(128) COLLATE utf8mb4_bin DEFAULT NULL,
  `created_at` bigint DEFAULT NULL,
  `updated_at` bigint DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_system_tasks_active_key` (`active_key`),
  UNIQUE KEY `idx_system_tasks_task_id` (`task_id`),
  KEY `idx_system_tasks_type` (`type`),
  KEY `idx_system_tasks_status` (`status`),
  KEY `idx_system_tasks_locked_by` (`locked_by`),
  KEY `idx_system_tasks_created_at` (`created_at`),
  KEY `idx_system_tasks_updated_at` (`updated_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `task_plugins` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `key` varchar(128) COLLATE utf8mb4_bin NOT NULL,
  `api_version` bigint NOT NULL,
  `version` varchar(64) COLLATE utf8mb4_bin NOT NULL,
  `source` longtext COLLATE utf8mb4_bin NOT NULL,
  `source_hash` varchar(64) COLLATE utf8mb4_bin NOT NULL,
  `icon` longtext COLLATE utf8mb4_bin,
  `enabled` tinyint(1) NOT NULL,
  `active` tinyint(1) NOT NULL,
  `created_at` bigint NOT NULL,
  `remark` text COLLATE utf8mb4_bin,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_task_plugin_key_version` (`key`,`version`),
  KEY `idx_task_plugins_active` (`active`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `tasks` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `created_at` bigint DEFAULT NULL,
  `updated_at` bigint DEFAULT NULL,
  `task_id` varchar(191) COLLATE utf8mb4_bin DEFAULT NULL,
  `platform` varchar(30) COLLATE utf8mb4_bin DEFAULT NULL,
  `user_id` bigint DEFAULT NULL,
  `group` varchar(50) COLLATE utf8mb4_bin DEFAULT NULL,
  `channel_id` bigint DEFAULT NULL,
  `quota` bigint DEFAULT NULL,
  `action` varchar(40) COLLATE utf8mb4_bin DEFAULT NULL,
  `status` varchar(20) COLLATE utf8mb4_bin DEFAULT NULL,
  `fail_reason` longtext COLLATE utf8mb4_bin,
  `submit_time` bigint DEFAULT NULL,
  `start_time` bigint DEFAULT NULL,
  `finish_time` bigint DEFAULT NULL,
  `progress` varchar(20) COLLATE utf8mb4_bin DEFAULT NULL,
  `properties` json DEFAULT NULL,
  `private_data` json DEFAULT NULL,
  `data` json DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_tasks_status` (`status`),
  KEY `idx_tasks_submit_time` (`submit_time`),
  KEY `idx_tasks_finish_time` (`finish_time`),
  KEY `idx_tasks_task_id` (`task_id`),
  KEY `idx_tasks_platform` (`platform`),
  KEY `idx_tasks_channel_id` (`channel_id`),
  KEY `idx_tasks_action` (`action`),
  KEY `idx_tasks_start_time` (`start_time`),
  KEY `idx_tasks_progress` (`progress`),
  KEY `idx_tasks_created_at` (`created_at`),
  KEY `idx_tasks_user_id` (`user_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `token_quota_grants` (
  `grant_id` varchar(64) COLLATE utf8mb4_bin NOT NULL,
  `token_id` bigint NOT NULL,
  `user_id` bigint NOT NULL,
  `quota` bigint NOT NULL,
  `source` varchar(16) COLLATE utf8mb4_bin NOT NULL,
  `created_at` bigint NOT NULL,
  PRIMARY KEY (`grant_id`),
  KEY `idx_token_quota_grants_token_created_at` (`token_id`,`created_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `tokens` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `user_id` bigint DEFAULT NULL,
  `key` varchar(128) COLLATE utf8mb4_bin DEFAULT NULL,
  `status` bigint DEFAULT '1',
  `name` varchar(191) COLLATE utf8mb4_bin DEFAULT NULL,
  `created_time` bigint DEFAULT NULL,
  `accessed_time` bigint DEFAULT NULL,
  `expired_time` bigint DEFAULT '-1',
  `remain_quota` bigint DEFAULT '0',
  `unlimited_quota` tinyint(1) DEFAULT NULL,
  `model_limits_enabled` tinyint(1) DEFAULT NULL,
  `model_limits` text COLLATE utf8mb4_bin,
  `allow_ips` varchar(191) COLLATE utf8mb4_bin DEFAULT '',
  `used_quota` bigint DEFAULT '0',
  `group` varchar(191) COLLATE utf8mb4_bin DEFAULT '',
  `cross_group_retry` tinyint(1) DEFAULT NULL,
  `auto_groups` text COLLATE utf8mb4_bin,
  `deleted_at` datetime(6) DEFAULT NULL,
  `allow_user_quota_query` tinyint(1) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_tokens_key` (`key`),
  KEY `idx_tokens_user_id` (`user_id`),
  KEY `idx_tokens_name` (`name`),
  KEY `idx_tokens_deleted_at` (`deleted_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `top_ups` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `user_id` bigint DEFAULT NULL,
  `amount` bigint DEFAULT NULL,
  `money` double DEFAULT NULL,
  `trade_no` varchar(255) COLLATE utf8mb4_bin DEFAULT NULL,
  `payment_method` varchar(50) COLLATE utf8mb4_bin DEFAULT NULL,
  `payment_provider` varchar(50) COLLATE utf8mb4_bin DEFAULT '',
  `create_time` bigint DEFAULT NULL,
  `complete_time` bigint DEFAULT NULL,
  `status` longtext COLLATE utf8mb4_bin,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uni_top_ups_trade_no` (`trade_no`),
  KEY `idx_top_ups_user_id` (`user_id`),
  KEY `idx_top_ups_trade_no` (`trade_no`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `two_fa_backup_codes` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `user_id` bigint NOT NULL,
  `code_hash` varchar(255) COLLATE utf8mb4_bin NOT NULL,
  `is_used` tinyint(1) DEFAULT NULL,
  `used_at` datetime(6) DEFAULT NULL,
  `created_at` datetime(6) DEFAULT NULL,
  `deleted_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_two_fa_backup_codes_user_id` (`user_id`),
  KEY `idx_two_fa_backup_codes_deleted_at` (`deleted_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `two_fas` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `user_id` bigint NOT NULL,
  `secret` varchar(255) COLLATE utf8mb4_bin NOT NULL,
  `is_enabled` tinyint(1) DEFAULT NULL,
  `failed_attempts` bigint DEFAULT '0',
  `locked_until` datetime(6) DEFAULT NULL,
  `last_used_at` datetime(6) DEFAULT NULL,
  `created_at` datetime(6) DEFAULT NULL,
  `updated_at` datetime(6) DEFAULT NULL,
  `deleted_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uni_two_fas_user_id` (`user_id`),
  KEY `idx_two_fas_deleted_at` (`deleted_at`),
  KEY `idx_two_fas_user_id` (`user_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `user_access_tokens` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `user_id` bigint DEFAULT NULL,
  `name` varchar(64) COLLATE utf8mb4_bin DEFAULT NULL,
  `token_hash` varchar(64) COLLATE utf8mb4_bin DEFAULT NULL,
  `token_hint` varchar(8) COLLATE utf8mb4_bin DEFAULT NULL,
  `scopes` varchar(2048) COLLATE utf8mb4_bin DEFAULT NULL,
  `expires_at` bigint DEFAULT NULL,
  `last_used_at` bigint DEFAULT NULL,
  `last_used_ip` varchar(64) COLLATE utf8mb4_bin DEFAULT NULL,
  `created_at` bigint DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_user_access_tokens_token_hash` (`token_hash`),
  KEY `idx_user_access_tokens_user_id` (`user_id`),
  KEY `idx_user_access_tokens_expires_at` (`expires_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `user_oauth_bindings` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `user_id` bigint NOT NULL,
  `provider_id` bigint NOT NULL,
  `provider_user_id` varchar(256) COLLATE utf8mb4_bin NOT NULL,
  `created_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `ux_provider_userid` (`provider_id`,`provider_user_id`),
  UNIQUE KEY `ux_user_provider` (`user_id`,`provider_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `user_sessions` (
  `sid` varchar(64) COLLATE utf8mb4_bin NOT NULL,
  `user_id` bigint NOT NULL,
  `version` bigint NOT NULL DEFAULT '1',
  `user_auth_version` bigint NOT NULL,
  `status` varchar(16) COLLATE utf8mb4_bin NOT NULL,
  `refresh_hash` char(64) COLLATE utf8mb4_bin NOT NULL,
  `previous_refresh_hash` varchar(64) COLLATE utf8mb4_bin DEFAULT NULL,
  `previous_valid_until` bigint NOT NULL DEFAULT '0',
  `login_method` varchar(32) COLLATE utf8mb4_bin NOT NULL,
  `ip` varchar(64) COLLATE utf8mb4_bin DEFAULT NULL,
  `user_agent` text COLLATE utf8mb4_bin,
  `created_at` bigint DEFAULT NULL,
  `last_active_at` bigint NOT NULL,
  `expires_at` bigint NOT NULL,
  `revoked_at` bigint NOT NULL DEFAULT '0',
  `revoked_reason` varchar(64) COLLATE utf8mb4_bin DEFAULT NULL,
  PRIMARY KEY (`sid`),
  KEY `idx_user_sessions_expires_at` (`expires_at`),
  KEY `idx_user_sessions_user_status_expiry` (`user_id`,`status`,`expires_at`),
  KEY `idx_user_sessions_user_created` (`user_id`,`created_at`),
  KEY `idx_user_sessions_status_revoked` (`status`,`revoked_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `user_subscriptions` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `user_id` bigint DEFAULT NULL,
  `plan_id` bigint DEFAULT NULL,
  `amount_total` bigint NOT NULL DEFAULT '0',
  `amount_used` bigint NOT NULL DEFAULT '0',
  `start_time` bigint DEFAULT NULL,
  `end_time` bigint DEFAULT NULL,
  `status` varchar(32) COLLATE utf8mb4_bin DEFAULT NULL,
  `source` varchar(32) COLLATE utf8mb4_bin DEFAULT 'order',
  `last_reset_time` bigint DEFAULT '0',
  `next_reset_time` bigint DEFAULT '0',
  `upgrade_group` varchar(64) COLLATE utf8mb4_bin DEFAULT '',
  `prev_user_group` varchar(64) COLLATE utf8mb4_bin DEFAULT '',
  `downgrade_group` varchar(64) COLLATE utf8mb4_bin DEFAULT '',
  `allow_wallet_overflow` tinyint(1) DEFAULT NULL,
  `created_at` bigint DEFAULT NULL,
  `updated_at` bigint DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_user_sub_active` (`user_id`,`status`,`end_time`),
  KEY `idx_user_subscriptions_plan_id` (`plan_id`),
  KEY `idx_user_subscriptions_end_time` (`end_time`),
  KEY `idx_user_subscriptions_status` (`status`),
  KEY `idx_user_subscriptions_next_reset_time` (`next_reset_time`),
  KEY `idx_user_subscriptions_user_id` (`user_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `users` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `username` varchar(191) COLLATE utf8mb4_bin DEFAULT NULL,
  `password` longtext COLLATE utf8mb4_bin NOT NULL,
  `display_name` varchar(191) COLLATE utf8mb4_bin DEFAULT NULL,
  `role` bigint DEFAULT '1',
  `status` bigint DEFAULT '1',
  `email` varchar(191) COLLATE utf8mb4_bin DEFAULT NULL,
  `github_id` varchar(191) COLLATE utf8mb4_bin DEFAULT NULL,
  `discord_id` varchar(191) COLLATE utf8mb4_bin DEFAULT NULL,
  `oidc_id` varchar(191) COLLATE utf8mb4_bin DEFAULT NULL,
  `wechat_id` varchar(191) COLLATE utf8mb4_bin DEFAULT NULL,
  `telegram_id` varchar(191) COLLATE utf8mb4_bin DEFAULT NULL,
  `access_token` char(32) COLLATE utf8mb4_bin DEFAULT NULL,
  `access_token_created_at` bigint DEFAULT NULL,
  `quota` bigint DEFAULT '0',
  `used_quota` bigint DEFAULT '0',
  `request_count` bigint DEFAULT '0',
  `group` varchar(64) COLLATE utf8mb4_bin DEFAULT 'default',
  `aff_code` varchar(32) COLLATE utf8mb4_bin DEFAULT NULL,
  `aff_count` bigint DEFAULT '0',
  `aff_quota` bigint DEFAULT '0',
  `aff_history` bigint DEFAULT '0',
  `inviter_id` bigint DEFAULT NULL,
  `deleted_at` datetime(6) DEFAULT NULL,
  `linux_do_id` varchar(191) COLLATE utf8mb4_bin DEFAULT NULL,
  `setting` text COLLATE utf8mb4_bin,
  `remark` varchar(255) COLLATE utf8mb4_bin DEFAULT NULL,
  `stripe_customer` varchar(64) COLLATE utf8mb4_bin DEFAULT NULL,
  `created_at` bigint DEFAULT NULL,
  `last_login_at` bigint DEFAULT '0',
  `auth_version` bigint NOT NULL DEFAULT '1',
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_users_access_token` (`access_token`),
  UNIQUE KEY `idx_users_aff_code` (`aff_code`),
  UNIQUE KEY `uni_users_username` (`username`),
  KEY `idx_users_git_hub_id` (`github_id`),
  KEY `idx_users_discord_id` (`discord_id`),
  KEY `idx_users_oidc_id` (`oidc_id`),
  KEY `idx_users_telegram_id` (`telegram_id`),
  KEY `idx_users_inviter_id` (`inviter_id`),
  KEY `idx_users_username` (`username`),
  KEY `idx_users_we_chat_id` (`wechat_id`),
  KEY `idx_users_deleted_at` (`deleted_at`),
  KEY `idx_users_linux_do_id` (`linux_do_id`),
  KEY `idx_users_stripe_customer` (`stripe_customer`),
  KEY `idx_users_display_name` (`display_name`),
  KEY `idx_users_email` (`email`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE `vendors` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `name` varchar(128) COLLATE utf8mb4_bin NOT NULL,
  `description` text COLLATE utf8mb4_bin,
  `icon` varchar(128) COLLATE utf8mb4_bin DEFAULT NULL,
  `status` bigint DEFAULT '1',
  `created_time` bigint DEFAULT NULL,
  `updated_time` bigint DEFAULT NULL,
  `deleted_at` datetime(6) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_vendor_name_delete_at` (`name`,`deleted_at`),
  KEY `idx_vendors_deleted_at` (`deleted_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
