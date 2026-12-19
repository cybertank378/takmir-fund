-- =============================================================================
-- MasjidFin / TakmirFund — Idempotent Demo Data Seeder
-- =============================================================================
-- Executed via: make seed-demo
-- Seeds:
--   1) tenant_iam_db: Demo Active Tenant (demo-al-ikhlas), Demo Pending Tenant
--      (demo-musholla-annur), PRO/FREE subscriptions, and 4 finance roles.
--   2) ledger_db: Default ISAK 35 funds & COA, 3 POSTED journals (Infaq Jumat
--      Rp 4.500.000, Zakat Maal Rp 5.000.000, Beban Listrik Rp 650.000), and
--      1 PENDING_APPROVAL journal (Renovasi Tempat Wudhu Rp 2.500.000).
--   3) donation_db: 1 Active QRIS Campaign ("Wakaf Karpet Ruang Utama",
--      target Rp 25.000.000, collected Rp 9.750.000).
-- =============================================================================

\connect tenant_iam_db

DO $$
DECLARE
    v_active_tenant  UUID := '01950000-0000-7000-8000-000000000001';
    v_pending_tenant UUID := '01950000-0000-7000-8000-000000000002';
    v_super_admin    UUID := '01950000-0000-7000-8100-000000000001';
    v_owner          UUID := '01950000-0000-7000-8100-000000000003';
    v_treasurer      UUID := '01950000-0000-7000-8100-000000000004';
    v_auditor        UUID := '01950000-0000-7000-8100-000000000005';
    v_staff          UUID := '01950000-0000-7000-8100-000000000006';
BEGIN
    PERFORM set_config('app.current_tenant', v_active_tenant::text, true);

    INSERT INTO tenant_configs (
        tenant_id, slug, timezone, approval_threshold, public_transparency_enabled,
        payment_gateway_config, status, activated_by,
        mosque_name, mosque_code, mosque_type, address, region, synced_at
    ) VALUES (
        v_active_tenant, 'demo-al-ikhlas', 'Asia/Jakarta', 1000000, TRUE,
        '{}'::jsonb, 'ACTIVE', v_owner,
        'Masjid Agung Al-Ikhlas (Demo)', 'LTMNU-MA-T2 367101100100001', 'MASJID',
        'Jl. Kisamaun No. 1, Kel. Sukarasa, Kec. Tangerang, Kota Tangerang', 'Tangerang', NOW()
    )
    ON CONFLICT (tenant_id) DO UPDATE SET
        mosque_name = EXCLUDED.mosque_name,
        mosque_code = EXCLUDED.mosque_code,
        mosque_type = EXCLUDED.mosque_type,
        region      = EXCLUDED.region,
        status      = 'ACTIVE',
        updated_at  = NOW();

    INSERT INTO subscriptions (id, tenant_id, plan_code, status)
    VALUES ('01950000-0000-7000-8200-000000000001', v_active_tenant, 'PRO', 'ACTIVE')
    ON CONFLICT (tenant_id) DO UPDATE SET
        plan_code  = 'PRO',
        status     = 'ACTIVE',
        updated_at = NOW();

    INSERT INTO tenant_finance_roles (id, tenant_id, user_id, finance_role, is_active, assigned_by) VALUES
        ('01950000-0000-7000-8300-000000000001', v_active_tenant, v_owner,     'OWNER',     TRUE, v_owner),
        ('01950000-0000-7000-8300-000000000002', v_active_tenant, v_treasurer, 'TREASURER', TRUE, v_owner),
        ('01950000-0000-7000-8300-000000000003', v_active_tenant, v_auditor,   'AUDITOR',   TRUE, v_owner),
        ('01950000-0000-7000-8300-000000000004', v_active_tenant, v_staff,     'STAFF',     TRUE, v_owner)
    ON CONFLICT (tenant_id, user_id) DO UPDATE SET
        finance_role = EXCLUDED.finance_role,
        is_active    = TRUE,
        updated_at   = NOW();

    PERFORM set_config('app.current_tenant', v_pending_tenant::text, true);

    INSERT INTO tenant_configs (
        tenant_id, slug, timezone, approval_threshold, public_transparency_enabled,
        payment_gateway_config, status, activated_by,
        mosque_name, mosque_code, mosque_type, address, region, synced_at
    ) VALUES (
        v_pending_tenant, 'demo-musholla-annur', 'Asia/Jakarta', 1000000, TRUE,
        '{}'::jsonb, 'PENDING', v_super_admin,
        'Musholla An-Nur (Demo)', 'LTMNU-MU-T1 367101100200002', 'MUSHOLLA',
        'Jl. Ki Samaun Gg. An-Nur No. 12, Kel. Sukasari, Kec. Tangerang, Kota Tangerang', 'Tangerang', NOW()
    )
    ON CONFLICT (tenant_id) DO UPDATE SET
        mosque_name = EXCLUDED.mosque_name,
        mosque_code = EXCLUDED.mosque_code,
        mosque_type = EXCLUDED.mosque_type,
        region      = EXCLUDED.region,
        updated_at  = NOW();

    INSERT INTO subscriptions (id, tenant_id, plan_code, status)
    VALUES ('01950000-0000-7000-8200-000000000002', v_pending_tenant, 'FREE', 'ACTIVE')
    ON CONFLICT (tenant_id) DO NOTHING;
END $$;

\connect ledger_db

DO $$
DECLARE
    v_tenant     UUID := '01950000-0000-7000-8000-000000000001';
    v_treasurer  UUID := '01950000-0000-7000-8100-000000000004';
    v_fund_opr   UUID := '01950000-0000-7000-8400-000000000001';
    v_fund_zkt   UUID := '01950000-0000-7000-8400-000000000002';
    v_fund_wkf   UUID := '01950000-0000-7000-8400-000000000003';
    v_fund_pmb   UUID := '01950000-0000-7000-8400-000000000004';
    v_fund_ytm   UUID := '01950000-0000-7000-8400-000000000005';
    v_acc_1101   UUID;
    v_acc_1103   UUID;
    v_acc_4101   UUID;
    v_acc_4201   UUID;
    v_acc_5101   UUID;
    v_je_id      UUID;
BEGIN
    PERFORM set_config('app.current_tenant', v_tenant::text, true);

    INSERT INTO funds (id, tenant_id, code, name, restriction_type) VALUES
        (v_fund_opr, v_tenant, 'OPR', 'Dana Operasional / Infaq Umum', 'UNRESTRICTED'),
        (v_fund_zkt, v_tenant, 'ZKT', 'Dana Zakat', 'RESTRICTED'),
        (v_fund_wkf, v_tenant, 'WKF', 'Dana Wakaf', 'RESTRICTED'),
        (v_fund_pmb, v_tenant, 'PMB', 'Dana Pembangunan', 'RESTRICTED'),
        (v_fund_ytm, v_tenant, 'YTM', 'Dana Yatim & Dhuafa', 'RESTRICTED')
    ON CONFLICT (tenant_id, code) DO NOTHING;

    SELECT id INTO v_fund_opr FROM funds WHERE tenant_id = v_tenant AND code = 'OPR';
    SELECT id INTO v_fund_zkt FROM funds WHERE tenant_id = v_tenant AND code = 'ZKT';
    SELECT id INTO v_fund_pmb FROM funds WHERE tenant_id = v_tenant AND code = 'PMB';

    INSERT INTO accounts (id, tenant_id, fund_id, code, name, account_type, normal_balance, is_system) VALUES
        ('01950000-0000-7000-8500-000000000001', v_tenant, NULL,       '1101', 'Kas Tunai Masjid', 'ASSET', 'DEBIT', TRUE),
        ('01950000-0000-7000-8500-000000000002', v_tenant, v_fund_opr, '1102', 'Bank Operasional', 'ASSET', 'DEBIT', TRUE),
        ('01950000-0000-7000-8500-000000000003', v_tenant, NULL,       '1103', 'Bank Dana Terikat', 'ASSET', 'DEBIT', TRUE),
        ('01950000-0000-7000-8500-000000000004', v_tenant, v_fund_opr, '3101', 'Aset Neto Tanpa Pembatasan', 'NET_ASSET', 'CREDIT', TRUE),
        ('01950000-0000-7000-8500-000000000005', v_tenant, NULL,       '3201', 'Aset Neto Dengan Pembatasan', 'NET_ASSET', 'CREDIT', TRUE),
        ('01950000-0000-7000-8500-000000000006', v_tenant, v_fund_opr, '4101', 'Penerimaan Infaq & Kotak Amal', 'REVENUE', 'CREDIT', TRUE),
        ('01950000-0000-7000-8500-000000000007', v_tenant, v_fund_zkt, '4201', 'Penerimaan Zakat', 'REVENUE', 'CREDIT', TRUE),
        ('01950000-0000-7000-8500-000000000008', v_tenant, v_fund_pmb, '4202', 'Penerimaan Wakaf & Pembangunan', 'REVENUE', 'CREDIT', TRUE),
        ('01950000-0000-7000-8500-000000000009', v_tenant, v_fund_opr, '5101', 'Beban Operasional & Utilitas Masjid', 'EXPENSE', 'DEBIT', TRUE),
        ('01950000-0000-7000-8500-000000000010', v_tenant, NULL,       '5201', 'Penyaluran Dana Terikat', 'EXPENSE', 'DEBIT', TRUE)
    ON CONFLICT (tenant_id, code) DO NOTHING;

    SELECT id INTO v_acc_1101 FROM accounts WHERE tenant_id = v_tenant AND code = '1101';
    SELECT id INTO v_acc_1103 FROM accounts WHERE tenant_id = v_tenant AND code = '1103';
    SELECT id INTO v_acc_4101 FROM accounts WHERE tenant_id = v_tenant AND code = '4101';
    SELECT id INTO v_acc_4201 FROM accounts WHERE tenant_id = v_tenant AND code = '4201';
    SELECT id INTO v_acc_5101 FROM accounts WHERE tenant_id = v_tenant AND code = '5101';

    -- 1. POSTED: Infaq Jumat Rp 4.500.000
    IF NOT EXISTS (SELECT 1 FROM journal_entries WHERE tenant_id = v_tenant AND idempotency_key = 'demo-seed-infaq-jumat') THEN
        v_je_id := '01950000-0000-7000-8600-000000000001';
        INSERT INTO journal_entries (id, tenant_id, entry_number, idempotency_key, transaction_date, description, source_type, status, created_by, posted_at)
        VALUES (v_je_id, v_tenant, 'JE-DEMO-0001', 'demo-seed-infaq-jumat', CURRENT_DATE - 2, 'Infaq Kotak Amal Sholat Jumat (Demo)', 'MANUAL', 'POSTED', v_treasurer, NOW());
        INSERT INTO journal_lines (id, tenant_id, journal_entry_id, account_id, fund_id, debit, credit) VALUES
            ('01950000-0000-7000-8610-000000000001', v_tenant, v_je_id, v_acc_1101, v_fund_opr, 4500000, 0),
            ('01950000-0000-7000-8610-000000000002', v_tenant, v_je_id, v_acc_4101, v_fund_opr, 0, 4500000);
    END IF;

    -- 2. POSTED: Zakat Maal Rp 5.000.000
    IF NOT EXISTS (SELECT 1 FROM journal_entries WHERE tenant_id = v_tenant AND idempotency_key = 'demo-seed-zakat-maal') THEN
        v_je_id := '01950000-0000-7000-8600-000000000002';
        INSERT INTO journal_entries (id, tenant_id, entry_number, idempotency_key, transaction_date, description, source_type, status, created_by, posted_at)
        VALUES (v_je_id, v_tenant, 'JE-DEMO-0002', 'demo-seed-zakat-maal', CURRENT_DATE - 1, 'Penerimaan Zakat Maal Jamaah (Demo)', 'MANUAL', 'POSTED', v_treasurer, NOW());
        INSERT INTO journal_lines (id, tenant_id, journal_entry_id, account_id, fund_id, debit, credit) VALUES
            ('01950000-0000-7000-8610-000000000003', v_tenant, v_je_id, v_acc_1103, v_fund_zkt, 5000000, 0),
            ('01950000-0000-7000-8610-000000000004', v_tenant, v_je_id, v_acc_4201, v_fund_zkt, 0, 5000000);
    END IF;

    -- 3. POSTED: Beban Listrik Masjid Rp 650.000
    IF NOT EXISTS (SELECT 1 FROM journal_entries WHERE tenant_id = v_tenant AND idempotency_key = 'demo-seed-beban-listrik') THEN
        v_je_id := '01950000-0000-7000-8600-000000000003';
        INSERT INTO journal_entries (id, tenant_id, entry_number, idempotency_key, transaction_date, description, source_type, status, created_by, posted_at)
        VALUES (v_je_id, v_tenant, 'JE-DEMO-0003', 'demo-seed-beban-listrik', CURRENT_DATE - 1, 'Pembayaran Beban Listrik Masjid (Demo)', 'MANUAL', 'POSTED', v_treasurer, NOW());
        INSERT INTO journal_lines (id, tenant_id, journal_entry_id, account_id, fund_id, debit, credit) VALUES
            ('01950000-0000-7000-8610-000000000005', v_tenant, v_je_id, v_acc_5101, v_fund_opr, 650000, 0),
            ('01950000-0000-7000-8610-000000000006', v_tenant, v_je_id, v_acc_1101, v_fund_opr, 0, 650000);
    END IF;

    -- 4. PENDING_APPROVAL: Renovasi Tempat Wudhu Rp 2.500.000 (> threshold Rp 1.000.000)
    IF NOT EXISTS (SELECT 1 FROM journal_entries WHERE tenant_id = v_tenant AND idempotency_key = 'demo-seed-renovasi-wudhu') THEN
        v_je_id := '01950000-0000-7000-8600-000000000004';
        INSERT INTO journal_entries (id, tenant_id, entry_number, idempotency_key, transaction_date, description, source_type, status, created_by)
        VALUES (v_je_id, v_tenant, 'JE-DEMO-0004', 'demo-seed-renovasi-wudhu', CURRENT_DATE, 'Renovasi Tempat Wudhu (Menunggu Persetujuan Ketua DKM)', 'MANUAL', 'PENDING_APPROVAL', v_treasurer);
        INSERT INTO journal_lines (id, tenant_id, journal_entry_id, account_id, fund_id, debit, credit) VALUES
            ('01950000-0000-7000-8610-000000000007', v_tenant, v_je_id, v_acc_5101, v_fund_opr, 2500000, 0),
            ('01950000-0000-7000-8610-000000000008', v_tenant, v_je_id, v_acc_1101, v_fund_opr, 0, 2500000);
    END IF;
END $$;

\connect donation_db

DO $$
DECLARE
    v_tenant   UUID := '01950000-0000-7000-8000-000000000001';
    v_fund_wkf UUID := '01950000-0000-7000-8400-000000000003';
BEGIN
    PERFORM set_config('app.current_tenant', v_tenant::text, true);

    INSERT INTO campaigns (
        id, tenant_id, fund_id, title, slug,
        target_amount, collected_amount, start_at, status
    ) VALUES (
        '01950000-0000-7000-8700-000000000001',
        v_tenant,
        v_fund_wkf,
        'Wakaf Karpet Ruang Utama',
        'wakaf-karpet-ruang-utama',
        25000000,
        9750000,
        NOW() - INTERVAL '14 days',
        'ACTIVE'
    )
    ON CONFLICT (tenant_id, slug) DO UPDATE SET
        title           = EXCLUDED.title,
        target_amount   = EXCLUDED.target_amount,
        collected_amount = GREATEST(campaigns.collected_amount, EXCLUDED.collected_amount),
        status          = 'ACTIVE',
        updated_at      = NOW();
END $$;
