package io.flowcatalyst.framework.flags.database;

import io.flowcatalyst.framework.core.AppBuilder;
import io.flowcatalyst.framework.core.Module;
import io.flowcatalyst.framework.database.MigrationSet;

/**
 * Contributes the {@code flags} PostgreSQL migration set ({@code fw_feature_flags},
 * {@code fw_feature_flag_overrides}, {@code fw_feature_flag_revisions}), shared byte-for-byte with
 * Go {@code go/flags/flagsdb}.
 */
public final class FlagsDatabaseModule implements Module {

  public static final String ID = "flags";

  @Override
  public String id() {
    return ID;
  }

  @Override
  public void register(AppBuilder app) {
    MigrationSet.contribute(app, FlagsDatabaseModule.class, "db/migration/flags");
  }
}
