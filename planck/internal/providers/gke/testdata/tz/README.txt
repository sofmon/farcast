Two files of the tz database, version 2026f, copied byte for byte from
/usr/share/zoneinfo on macOS on 2026-12-23:

  zone.tab    the time zones, each with the coordinates of its principal place
  tzdata.zi   the rules, of which only the links (old names) are read; its
              first line names the version, as 2026f-rearguard, the form
              macOS ships

Both are in the public domain, as each says in its own header.

../../regions_test.go computes ../../timezones.go from them. To move to a
newer version, copy both files again, change the version and the day above,
and run the command timezones.go's header names.
