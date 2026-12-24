import FarSightCore

extension InstallFixtures {
    /// The provider's public regions, for the prototype's map and list:
    /// farcast's own table, region for region and in its order. A test holds
    /// it equal to the one `farcast install --check` prints (the design's
    /// §5.12), which takes its place when the wizard runs farcast.
    public static let catalogue = RegionCatalogue(asOf: "2026-12-23", defaultID: "us-central1", regions: [
        region("africa-south1", "Johannesburg", "South Africa", .africa, -26, 28),
        region("asia-east1", "Changhua County", "Taiwan", .asiaPacific, 24, 121),
        region("asia-east2", "Hong Kong", "Hong Kong", .asiaPacific, 22, 114),
        region("asia-northeast1", "Tokyo", "Japan", .asiaPacific, 36, 140),
        region("asia-northeast2", "Osaka", "Japan", .asiaPacific, 35, 136),
        region("asia-northeast3", "Seoul", "South Korea", .asiaPacific, 38, 127),
        region("asia-south1", "Mumbai", "India", .asiaPacific, 19, 73),
        region("asia-south2", "Delhi", "India", .asiaPacific, 29, 77),
        region("asia-southeast1", "Jurong West", "Singapore", .asiaPacific, 1, 104),
        region("asia-southeast2", "Jakarta", "Indonesia", .asiaPacific, -6, 107),
        region("asia-southeast3", "Bangkok", "Thailand", .asiaPacific, 14, 101),
        region("australia-southeast1", "Sydney", "Australia", .asiaPacific, -34, 151),
        region("australia-southeast2", "Melbourne", "Australia", .asiaPacific, -38, 145),
        region("europe-central2", "Warsaw", "Poland", .europe, 52, 21),
        region("europe-north1", "Hamina", "Finland", .europe, 61, 27),
        region("europe-north2", "Stockholm", "Sweden", .europe, 59, 18),
        region("europe-southwest1", "Madrid", "Spain", .europe, 40, -4),
        region("europe-west1", "St. Ghislain", "Belgium", .europe, 50, 4),
        region("europe-west10", "Berlin", "Germany", .europe, 53, 13),
        region("europe-west12", "Turin", "Italy", .europe, 45, 8),
        region("europe-west2", "London", "England", .europe, 52, 0),
        region("europe-west3", "Frankfurt", "Germany", .europe, 50, 9),
        region("europe-west4", "Eemshaven", "Netherlands", .europe, 53, 7),
        region("europe-west6", "Zurich", "Switzerland", .europe, 47, 9),
        region("europe-west8", "Milan", "Italy", .europe, 45, 9),
        region("europe-west9", "Paris", "France", .europe, 49, 2),
        region("me-central1", "Doha", "Qatar", .middleEast, 25, 52),
        region("me-central2", "Dammam", "Saudi Arabia", .middleEast, 26, 50, .invoicedBillingOnly),
        region("me-west1", "Tel Aviv", "Israel", .middleEast, 32, 35),
        region("northamerica-northeast1", "Montréal, Québec", "Canada", .northAmerica, 46, -74),
        region("northamerica-northeast2", "Toronto, Ontario", "Canada", .northAmerica, 44, -79),
        region("northamerica-south1", "Queretaro", "Mexico", .northAmerica, 21, -100),
        region("southamerica-east1", "Osasco, São Paulo", "Brazil", .southAmerica, -24, -47),
        region("southamerica-west1", "Santiago", "Chile", .southAmerica, -33, -71),
        region("us-central1", "Council Bluffs, Iowa", "United States", .northAmerica, 41, -96),
        region("us-east1", "Moncks Corner, South Carolina", "United States", .northAmerica, 33, -80),
        region("us-east4", "Ashburn, Virginia", "United States", .northAmerica, 39, -77),
        region("us-east5", "Columbus, Ohio", "United States", .northAmerica, 40, -83),
        region("us-south1", "Dallas, Texas", "United States", .northAmerica, 33, -97),
        region("us-west1", "The Dalles, Oregon", "United States", .northAmerica, 46, -121),
        region("us-west2", "Los Angeles, California", "United States", .northAmerica, 34, -118),
        region("us-west3", "Salt Lake City, Utah", "United States", .northAmerica, 41, -112),
        region("us-west4", "Las Vegas, Nevada", "United States", .northAmerica, 36, -115),
    ])

    private static func region(
        _ id: String, _ place: String, _ country: String, _ continent: Continent,
        _ latitude: Int, _ longitude: Int, _ access: Region.Access = .open
    ) -> Region {
        Region(
            id: id, place: place, country: country, continent: continent,
            latitude: latitude, longitude: longitude, access: access,
            timeZones: timeZones[id, default: ""].split(whereSeparator: \.isWhitespace).map(String.init)
        )
    }

    /// The time zones whose suggestion each region is: the open region
    /// nearest, by great-circle distance, to the place the tz database's
    /// zone.tab (version 2026f) gives the zone, and for a name zone.tab does
    /// not list, that of the zone the database links it to. macOS still uses
    /// such names: India's is Asia/Calcutta. A name that is no place, as GMT
    /// and EST are, is left out, and falls to the catalogue's default.
    private static let timeZones: [String: String] = [
        "africa-south1": """
            Africa/Asmera Africa/Blantyre Africa/Brazzaville Africa/Bujumbura Africa/Dar_es_Salaam Africa/Douala Africa/Gaborone Africa/Harare
            Africa/Johannesburg Africa/Kampala Africa/Kigali Africa/Kinshasa Africa/Libreville Africa/Luanda Africa/Lubumbashi Africa/Lusaka
            Africa/Malabo Africa/Maputo Africa/Maseru Africa/Mbabane Africa/Nairobi Africa/Sao_Tome Africa/Windhoek Antarctica/Mawson
            Antarctica/Syowa Antarctica/Troll Atlantic/St_Helena Indian/Antananarivo Indian/Comoro Indian/Kerguelen Indian/Mauritius
            Indian/Mayotte Indian/Reunion
            """,
        "asia-east1": """
            Asia/Chongqing Asia/Chungking Asia/Harbin Asia/Jayapura Asia/Manila Asia/Shanghai Asia/Taipei PRC Pacific/Palau ROC
            """,
        "asia-east2": """
            Asia/Hong_Kong Asia/Macao Asia/Macau Hongkong
            """,
        "asia-northeast1": """
            America/Adak America/Atka Asia/Anadyr Asia/Kamchatka Asia/Magadan Asia/Sakhalin Asia/Srednekolymsk Asia/Tokyo Japan Kwajalein
            Pacific/Chuuk Pacific/Guam Pacific/Kosrae Pacific/Kwajalein Pacific/Majuro Pacific/Midway Pacific/Pohnpei Pacific/Saipan
            Pacific/Wake US/Aleutian
            """,
        "asia-northeast3": """
            Asia/Chita Asia/Choibalsan Asia/Irkutsk Asia/Khandyga Asia/Krasnoyarsk Asia/Pyongyang Asia/Seoul Asia/Ulaanbaatar Asia/Ulan_Bator
            Asia/Ust-Nera Asia/Vladivostok Asia/Yakutsk ROK
            """,
        "asia-south1": """
            Asia/Colombo Asia/Karachi Indian/Chagos Indian/Mahe Indian/Maldives
            """,
        "asia-south2": """
            Asia/Almaty Asia/Barnaul Asia/Bishkek Asia/Calcutta Asia/Dacca Asia/Dhaka Asia/Dushanbe Asia/Hovd Asia/Kabul Asia/Kashgar
            Asia/Kathmandu Asia/Katmandu Asia/Kolkata Asia/Novokuznetsk Asia/Novosibirsk Asia/Qyzylorda Asia/Samarkand Asia/Tashkent
            Asia/Thimbu Asia/Thimphu Asia/Tomsk Asia/Urumqi
            """,
        "asia-southeast1": """
            Asia/Brunei Asia/Kuala_Lumpur Asia/Kuching Asia/Pontianak Asia/Singapore Singapore
            """,
        "asia-southeast2": """
            Asia/Dili Asia/Jakarta Asia/Makassar Asia/Ujung_Pandang Australia/Darwin Australia/North Indian/Christmas Indian/Cocos
            """,
        "asia-southeast3": """
            Asia/Bangkok Asia/Ho_Chi_Minh Asia/Phnom_Penh Asia/Rangoon Asia/Saigon Asia/Vientiane Asia/Yangon
            """,
        "australia-southeast1": """
            Antarctica/South_Pole Australia/ACT Australia/Brisbane Australia/Canberra Australia/LHI Australia/Lindeman Australia/Lord_Howe
            Australia/NSW Australia/Queensland Australia/Sydney NZ NZ-CHAT Pacific/Apia Pacific/Auckland Pacific/Bougainville Pacific/Chatham
            Pacific/Efate Pacific/Enderbury Pacific/Fakaofo Pacific/Fiji Pacific/Funafuti Pacific/Guadalcanal Pacific/Kanton Pacific/Nauru
            Pacific/Niue Pacific/Norfolk Pacific/Noumea Pacific/Pago_Pago Pacific/Ponape Pacific/Port_Moresby Pacific/Rarotonga Pacific/Samoa
            Pacific/Tahiti Pacific/Tarawa Pacific/Tongatapu Pacific/Truk Pacific/Wallis Pacific/Yap US/Samoa
            """,
        "australia-southeast2": """
            Antarctica/Casey Antarctica/Davis Antarctica/DumontDUrville Antarctica/Macquarie Antarctica/McMurdo Antarctica/Vostok
            Australia/Adelaide Australia/Broken_Hill Australia/Currie Australia/Eucla Australia/Hobart Australia/Melbourne Australia/Perth
            Australia/South Australia/Tasmania Australia/Victoria Australia/West Australia/Yancowinna
            """,
        "europe-central2": """
            Europe/Belgrade Europe/Bratislava Europe/Bucharest Europe/Budapest Europe/Chisinau Europe/Kaliningrad Europe/Kiev Europe/Kyiv
            Europe/Minsk Europe/Simferopol Europe/Sofia Europe/Tiraspol Europe/Uzhgorod Europe/Vienna Europe/Vilnius Europe/Volgograd
            Europe/Warsaw Europe/Zaporozhye Poland
            """,
        "europe-north1": """
            Arctic/Longyearbyen Asia/Aqtobe Asia/Omsk Asia/Oral Asia/Qostanay Asia/Yekaterinburg Europe/Helsinki Europe/Kirov Europe/Moscow
            Europe/Samara Europe/Saratov Europe/Tallinn Europe/Ulyanovsk W-SU
            """,
        "europe-north2": """
            America/Danmarkshavn America/Scoresbysund Europe/Mariehamn Europe/Oslo Europe/Riga Europe/Stockholm
            """,
        "europe-southwest1": """
            Africa/Abidjan Africa/Accra Africa/Algiers Africa/Bamako Africa/Banjul Africa/Bissau Africa/Casablanca Africa/Ceuta Africa/Conakry
            Africa/Dakar Africa/El_Aaiun Africa/Freetown Africa/Lagos Africa/Lome Africa/Monrovia Africa/Niamey Africa/Nouakchott
            Africa/Ouagadougou Africa/Porto-Novo Africa/Timbuktu Atlantic/Azores Atlantic/Canary Atlantic/Cape_Verde Atlantic/Madeira
            Europe/Andorra Europe/Gibraltar Europe/Lisbon Europe/Madrid Iceland Portugal
            """,
        "europe-west1": """
            Europe/Brussels Europe/Luxembourg
            """,
        "europe-west2": """
            Atlantic/Faeroe Atlantic/Faroe Atlantic/Reykjavik Eire Europe/Belfast Europe/Dublin Europe/Isle_of_Man Europe/London GB GB-Eire
            """,
        "europe-west4": """
            Europe/Amsterdam
            """,
        "europe-west6": """
            Europe/Busingen Europe/Ljubljana Europe/Vaduz Europe/Zagreb Europe/Zurich
            """,
        "europe-west8": """
            Africa/Tripoli Africa/Tunis Europe/Malta Europe/Podgorica Europe/Rome Europe/San_Marino Europe/Sarajevo Europe/Skopje
            Europe/Tirane Europe/Vatican Libya
            """,
        "europe-west9": """
            Europe/Guernsey Europe/Jersey Europe/Paris
            """,
        "europe-west10": """
            Atlantic/Jan_Mayen Europe/Berlin Europe/Copenhagen Europe/Prague
            """,
        "europe-west12": """
            Europe/Monaco
            """,
        "me-central1": """
            Africa/Addis_Ababa Africa/Asmara Africa/Djibouti Africa/Mogadishu Asia/Aden Asia/Ashgabat Asia/Ashkhabad Asia/Bahrain Asia/Dubai
            Asia/Kuwait Asia/Muscat Asia/Qatar Asia/Riyadh Asia/Tehran Iran
            """,
        "me-west1": """
            Africa/Bangui Africa/Cairo Africa/Juba Africa/Khartoum Africa/Ndjamena Asia/Amman Asia/Aqtau Asia/Atyrau Asia/Baghdad Asia/Baku
            Asia/Beirut Asia/Damascus Asia/Famagusta Asia/Gaza Asia/Hebron Asia/Istanbul Asia/Jerusalem Asia/Nicosia Asia/Tbilisi
            Asia/Tel_Aviv Asia/Yerevan Egypt Europe/Astrakhan Europe/Athens Europe/Istanbul Europe/Nicosia Israel Turkey
            """,
        "northamerica-northeast1": """
            America/Blanc-Sablon America/Glace_Bay America/Godthab America/Goose_Bay America/Halifax America/Iqaluit America/Miquelon
            America/Moncton America/Nuuk America/Pangnirtung America/Rankin_Inlet America/Resolute America/St_Johns America/Thule
            Canada/Atlantic Canada/Newfoundland
            """,
        "northamerica-northeast2": """
            America/Montreal America/Nipigon America/Thunder_Bay America/Toronto Canada/Eastern
            """,
        "northamerica-south1": """
            America/Bahia_Banderas America/Belize America/Cancun America/Coral_Harbour America/Costa_Rica America/El_Salvador
            America/Guatemala America/Guayaquil America/Managua America/Matamoros America/Mazatlan America/Merida America/Mexico_City
            America/Monterrey America/Panama America/Tegucigalpa Mexico/BajaSur Mexico/General Pacific/Galapagos Pacific/Gambier
            """,
        "southamerica-east1": """
            America/Araguaina America/Asuncion America/Bahia America/Belem America/Boa_Vista America/Campo_Grande America/Cayenne
            America/Cuiaba America/Fortaleza America/Guyana America/Maceio America/Manaus America/Noronha America/Paramaribo
            America/Porto_Velho America/Recife America/Santarem America/Sao_Paulo Atlantic/South_Georgia Brazil/DeNoronha Brazil/East
            Brazil/West
            """,
        "southamerica-west1": """
            America/Argentina/Buenos_Aires America/Argentina/Catamarca America/Argentina/ComodRivadavia America/Argentina/Cordoba
            America/Argentina/Jujuy America/Argentina/La_Rioja America/Argentina/Mendoza America/Argentina/Rio_Gallegos
            America/Argentina/Salta America/Argentina/San_Juan America/Argentina/San_Luis America/Argentina/Tucuman America/Argentina/Ushuaia
            America/Buenos_Aires America/Catamarca America/Cordoba America/Coyhaique America/Eirunepe America/Jujuy America/La_Paz
            America/Lima America/Mendoza America/Montevideo America/Porto_Acre America/Punta_Arenas America/Rio_Branco America/Rosario
            America/Santiago Antarctica/Palmer Antarctica/Rothera Atlantic/Stanley Brazil/Acre Chile/Continental Chile/EasterIsland
            Pacific/Easter Pacific/Pitcairn
            """,
        "us-central1": """
            America/Atikokan America/North_Dakota/Beulah America/North_Dakota/Center America/North_Dakota/New_Salem America/Rainy_River
            America/Winnipeg Canada/Central
            """,
        "us-east1": """
            America/Anguilla America/Antigua America/Aruba America/Barbados America/Bogota America/Caracas America/Cayman America/Curacao
            America/Dominica America/Grand_Turk America/Grenada America/Guadeloupe America/Havana America/Jamaica America/Kralendijk
            America/Lower_Princes America/Marigot America/Martinique America/Montserrat America/Nassau America/Port-au-Prince
            America/Port_of_Spain America/Puerto_Rico America/Santo_Domingo America/St_Barthelemy America/St_Kitts America/St_Lucia
            America/St_Thomas America/St_Vincent America/Tortola America/Virgin Cuba Jamaica
            """,
        "us-east4": """
            America/New_York Atlantic/Bermuda US/Eastern
            """,
        "us-east5": """
            America/Chicago America/Detroit America/Fort_Wayne America/Indiana/Indianapolis America/Indiana/Knox America/Indiana/Marengo
            America/Indiana/Petersburg America/Indiana/Tell_City America/Indiana/Vevay America/Indiana/Vincennes America/Indiana/Winamac
            America/Indianapolis America/Kentucky/Louisville America/Kentucky/Monticello America/Knox_IN America/Louisville America/Menominee
            US/Central US/East-Indiana US/Indiana-Starke US/Michigan
            """,
        "us-south1": """
            America/Chihuahua America/Ciudad_Juarez America/Ojinaga
            """,
        "us-west1": """
            America/Anchorage America/Cambridge_Bay America/Creston America/Dawson America/Dawson_Creek America/Edmonton America/Fort_Nelson
            America/Inuvik America/Juneau America/Metlakatla America/Nome America/Sitka America/Vancouver America/Whitehorse America/Yakutat
            America/Yellowknife Canada/Mountain Canada/Pacific Canada/Yukon US/Alaska
            """,
        "us-west2": """
            America/Ensenada America/Los_Angeles America/Santa_Isabel America/Tijuana Mexico/BajaNorte Pacific/Honolulu Pacific/Johnston
            Pacific/Kiritimati Pacific/Marquesas US/Hawaii US/Pacific
            """,
        "us-west3": """
            America/Boise America/Denver America/Regina America/Shiprock America/Swift_Current Canada/Saskatchewan Navajo US/Mountain
            """,
        "us-west4": """
            America/Hermosillo America/Phoenix US/Arizona
            """,
    ]
}
