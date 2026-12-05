package io.flowcatalyst.framework.flags;

import io.flowcatalyst.framework.context.Context;
import io.flowcatalyst.framework.flags.FlagModel.ClientOverrideInput;
import io.flowcatalyst.framework.flags.FlagModel.ManagedFlag;
import io.flowcatalyst.framework.flags.FlagModel.UpdateFlagInput;
import java.util.List;

/** Optional read/write management contract implemented by memory, database, redis, and platform drivers. */
public interface FlagManager {

  void syncDefinitions(List<FlagDefinition> definitions);

  List<ManagedFlag> listFlags();

  ManagedFlag getFlag(String key);

  ManagedFlag updateFlag(Context context, String key, UpdateFlagInput input);

  ManagedFlag setClientOverride(Context context, String key, String clientId, ClientOverrideInput input);

  ManagedFlag deleteClientOverride(Context context, String key, String clientId);

  void deleteOrphan(Context context, String key);
}
