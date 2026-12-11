-- 迁移时由 restore.sh --cutover 执行；不改渠道、模型和余额。
BEGIN;
INSERT INTO options (key, value)
VALUES ('ServerAddress', 'https://relay.cubework.me:8443'),
       ('RegisterEnabled', 'false'),
       ('PasswordRegisterEnabled', 'false')
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value;
-- TokenStatusDisabled = 2；保留 ID、Key、额度、日志和充值记录。
UPDATE tokens SET status = 2
WHERE user_id IS DISTINCT FROM 1 AND status IS DISTINCT FROM 2;
COMMIT;
