-- 迁移时由 restore.sh --cutover 执行；不改渠道、模型和余额。
BEGIN;
-- 这次源库已有历史消费与充值，空表表示导出范围有误。
DO $$
BEGIN
    IF NOT EXISTS (SELECT FROM logs) OR NOT EXISTS (SELECT FROM token_quota_grants) THEN
        RAISE EXCEPTION 'Expected usage logs and quota grants in migration snapshot';
    END IF;
END $$;
INSERT INTO options (key, value)
VALUES ('ServerAddress', 'https://relay.cubework.me:8443'),
       ('RegisterEnabled', 'false'),
       ('PasswordRegisterEnabled', 'false')
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value;
-- TokenStatusDisabled = 2；保留 ID、Key、额度、日志和充值记录。
UPDATE tokens SET status = 2
WHERE user_id IS DISTINCT FROM 1 AND status IS DISTINCT FROM 2;
COMMIT;
