ALTER TABLE "gb_sip_security_event" ADD COLUMN "disposition" TEXT CHECK ("disposition" IS NULL OR length("disposition") <= 32);
