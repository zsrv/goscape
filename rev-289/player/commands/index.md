# Commands

## Engine cheat commands

Built into the server engine (`modules/world/handlers_game.go`). Each needs a minimum **staff level** on the account that types it; a command typed without it does nothing. Some also depend on the **world**: a *production* world is one started with `world.node_production: true`, a *development* world one started without it (the default).

| Command | Staff level | World |
| --- | --- | --- |
| `::advancestat` | 3 (administrator) | any |
| `::ban` | 2 (moderator) | production only |
| `::broadcast` | 3 (administrator) | production only |
| `::closeoverlay` | 3 (administrator) | any |
| `::fly` | 4 (developer) | development only |
| `::getcoord` | 2 (moderator) | any |
| `::getvar` | 3 (administrator) | any |
| `::getvarother` | 3 (administrator) | production only |
| `::give` | 3 (administrator) | any |
| `::givecrap` | 3 (administrator) | any |
| `::givemany` | 3 (administrator) | any |
| `::giveother` | 3 (administrator) | production only |
| `::kick` | 2 (moderator) | production only |
| `::locadd` | 3 (administrator) | any |
| `::minme` | 3 (administrator) | any |
| `::mute` | 2 (moderator) | production only |
| `::naive` | 4 (developer) | development only |
| `::npcadd` | 3 (administrator) | any |
| `::openmain` | 3 (administrator) | any |
| `::openoverlay` | 3 (administrator) | any |
| `::random` | 4 (developer) | development only |
| `::reboot` | 3 (administrator) | production only |
| `::rebuild` | 4 (developer) | development only |
| `::reload` | 4 (developer) | development only |
| `::serverdrop` | 3 (administrator) | any |
| `::setstat` | 3 (administrator) | any |
| `::setvar` | 3 (administrator) | any |
| `::setvarother` | 3 (administrator) | production only |
| `::setvis` | 2 (moderator) | production only |
| `::slowreboot` | 3 (administrator) | production only |
| `::snapshot` | 3 (administrator) | any |
| `::speed` | 4 (developer) | development only |
| `::tele` | 2 (moderator) | any |
| `::teleother` | 3 (administrator) | production only |
| `::teleto` | 2 (moderator) | production only |

## Script commands (debugprocs)

Defined in RuneScript content as `[debugproc,name]`. Invoked with the debugproc prefix (default `~`, configurable via `world.node_debugproc_char`). They can be run by staff level 4 or higher, on a development world only.

| Command |
| --- |
| `~1hp` |
| `~1pray` |
| `~add_locs` |
| `~addobj` |
| `~addobj2` |
| `~addxp` |
| `~alkharid` |
| `~alleast` |
| `~allnorth` |
| `~allsouth` |
| `~allwest` |
| `~anim` |
| `~antilog` |
| `~ardy` |
| `~atele` |
| `~bank` |
| `~bank_f2p` |
| `~bank_preset` |
| `~both_heropoints` |
| `~brimhaven` |
| `~busy` |
| `~c` |
| `~c3a` |
| `~c4a` |
| `~camlook` |
| `~camreset` |
| `~camtest` |
| `~cannon_hit` |
| `~cat` |
| `~checkskull` |
| `~clearbank` |
| `~clearinv` |
| `~clearskull` |
| `~close` |
| `~com_vars` |
| `~completemc` |
| `~completequests` |
| `~coord` |
| `~coordclues` |
| `~cq` |
| `~cr` |
| `~cutcam` |
| `~cw` |
| `~damage` |
| `~dangerous_requeue` |
| `~death` |
| `~debug_murph` |
| `~delay` |
| `~dgc` |
| `~door_test` |
| `~dragslay` |
| `~dragslaybank` |
| `~dragslaystart` |
| `~draynor` |
| `~drop_feathers` |
| `~drop_items` |
| `~duel` |
| `~dueloffer` |
| `~duelwinnings` |
| `~eadgar_resetitems` |
| `~east` |
| `~elvarg` |
| `~energy` |
| `~entrana` |
| `~error` |
| `~falador` |
| `~findhero` |
| `~fishspots` |
| `~fishtest` |
| `~fletchbank` |
| `~fliproutebit` |
| `~fm` |
| `~fmbank` |
| `~fmtest` |
| `~foodbank` |
| `~gamesroom` |
| `~gang` |
| `~gb` |
| `~gc_test` |
| `~getmaze` |
| `~getpp` |
| `~getppm` |
| `~gf_test` |
| `~giants` |
| `~giveclues` |
| `~givemc` |
| `~giverunes` |
| `~givetrawler` |
| `~godbab` |
| `~gold_test` |
| `~greenland` |
| `~hasmc` |
| `~hed` |
| `~help` |
| `~hero` |
| `~heu` |
| `~hit` |
| `~hm` |
| `~hmboss` |
| `~home` |
| `~huntall_primary` |
| `~huntall_secondary` |
| `~ikd` |
| `~iku` |
| `~imp` |
| `~inv_dropitem_delayed` |
| `~itele` |
| `~itest` |
| `~jf` |
| `~kbd` |
| `~killme` |
| `~kq` |
| `~kqstun` |
| `~kqtele` |
| `~kqtest1` |
| `~kqtest2` |
| `~kqtest3` |
| `~kqtest4` |
| `~kqtest5` |
| `~kqtest6` |
| `~lag` |
| `~lb` |
| `~lf` |
| `~lg` |
| `~lgem` |
| `~lineofwalk` |
| `~loc` |
| `~loc_add_del` |
| `~loc_add_dynamic` |
| `~loc_add_static` |
| `~loc_anim` |
| `~loc_change_back` |
| `~loc_change_dynamic` |
| `~loc_change_error` |
| `~loc_change_inactive` |
| `~loc_del_change` |
| `~loc_del_event` |
| `~loc_findallzone1` |
| `~lockalltracks` |
| `~longqueue` |
| `~lv` |
| `~lw` |
| `~ma` |
| `~macro_event` |
| `~magicbank` |
| `~map_blocked` |
| `~map_findsquare` |
| `~map_playercount` |
| `~maxme` |
| `~maze` |
| `~mazeend` |
| `~mc` |
| `~mctele` |
| `~members` |
| `~minstat` |
| `~misc_print` |
| `~misc_quest_finish` |
| `~misc_quest_reset` |
| `~misc_rewind` |
| `~misc_set_optimum` |
| `~misc_tele` |
| `~misc_tele_queen` |
| `~misc_update` |
| `~mmch2` |
| `~mmch3` |
| `~mmch4` |
| `~monkey` |
| `~mortton` |
| `~north` |
| `~npc` |
| `~npc_anim` |
| `~npc_change_dynamic` |
| `~npc_change_static` |
| `~npc_del_change` |
| `~npc_del_change_static` |
| `~npc_find` |
| `~npc_find1` |
| `~npc_find2` |
| `~npc_findall` |
| `~npc_findallany` |
| `~npc_findallany2` |
| `~npc_hasop` |
| `~npc_hunt1` |
| `~npc_huntall` |
| `~npc_huntall_secondary` |
| `~npc_los1` |
| `~npc_spawn_ci` |
| `~npc_spawn_player` |
| `~obj_findallzone1` |
| `~objbox` |
| `~open` |
| `~pcs` |
| `~players` |
| `~poison` |
| `~portsarim` |
| `~pos` |
| `~pp1` |
| `~pp2` |
| `~pp3` |
| `~pp4` |
| `~pt` |
| `~pvp` |
| `~pvpstun1` |
| `~pvpstun2` |
| `~quest` |
| `~quests` |
| `~queue` |
| `~random` |
| `~random_event` |
| `~reset` |
| `~reset_mm` |
| `~resetmortton` |
| `~resetquests` |
| `~resetrungs` |
| `~resettbwt` |
| `~rimmington` |
| `~rq` |
| `~sa` |
| `~seers` |
| `~seq` |
| `~setmortton` |
| `~setpp` |
| `~setppm` |
| `~setroute` |
| `~settbwt` |
| `~settbwtflags` |
| `~setup_druidic_ritual` |
| `~setup_dwarf_cannon` |
| `~setup_monks_friend` |
| `~setup_sheep_herder` |
| `~setup_temple_of_ikov` |
| `~setup_waterfall_quest` |
| `~setup_witches_house` |
| `~singles` |
| `~skull` |
| `~slqb` |
| `~south` |
| `~specweps` |
| `~spkm` |
| `~spotanim` |
| `~stat_boost` |
| `~stat_drain` |
| `~stunned` |
| `~tbwtcs2` |
| `~tbwtstatus` |
| `~tc` |
| `~tcm` |
| `~test_sail` |
| `~testloc2` |
| `~testmaze` |
| `~testpuz` |
| `~testroom` |
| `~tew` |
| `~transmogrify` |
| `~trawler` |
| `~trawler_loot` |
| `~unlockalltracks` |
| `~upb` |
| `~upd` |
| `~upr` |
| `~upu` |
| `~varrock` |
| `~west` |
| `~wildy` |
| `~wptest` |
| `~wtb` |
| `~wtd` |
| `~wtu` |
| `~zone` |
| `~zqb` |
| `~zqd` |
| `~zqr` |
| `~zqu` |
