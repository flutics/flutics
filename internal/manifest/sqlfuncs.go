package manifest

import (
	"regexp"
	"strings"
)

// Built-in functions app SQL may call. Anything else is refused at publish, so
// a function added by a new Postgres version or an extension stays out until
// someone has read what it does. Leave out functions that run SQL given as
// text, read the catalog, files or settings, or change session state.
var allowedFuncs = funcSet(`
	abs acos acosd acosh asin asind asinh atan atan2 atan2d atand atanh cbrt ceil ceiling cos cosd cosh cot cotd
	degrees div erf erfc exp factorial floor gcd lcm ln log log10 min_scale mod pi pow power radians random
	random_normal round scale sign sin sind sinh sqrt tan tand tanh trim_scale trunc width_bucket

	ascii bit_count bit_length btrim casefold char_length character_length chr concat concat_ws convert convert_from
	convert_to crc32 crc32c decode encode format get_bit get_byte initcap is_normalized left length like_escape lower
	lpad ltrim md5 normalize octet_length overlay parse_ident position quote_ident quote_literal quote_nullable
	regexp_count regexp_instr regexp_like regexp_match regexp_matches regexp_replace regexp_split_to_array
	regexp_split_to_table regexp_substr repeat replace reverse right rpad rtrim set_bit set_byte sha224 sha256
	sha384 sha512 similar_escape similar_to_escape split_part starts_with string_to_array string_to_table strpos
	substr substring to_ascii to_bin to_hex to_oct translate unistr upper

	age clock_timestamp date_add date_bin date_part date_subtract date_trunc extract isfinite justify_days
	justify_hours justify_interval make_date make_interval make_time make_timestamp make_timestamptz now overlaps
	statement_timestamp timeofday timezone to_char to_date to_number to_timestamp transaction_timestamp

	bool bpchar bytea cidr date float4 float8 inet int2 int4 int8 interval json jsonb macaddr money numeric text time
	timestamp timestamptz timetz uuid varchar

	any_value array_agg avg bit_and bit_or bit_xor bool_and bool_or corr count covar_pop covar_samp every json_agg
	json_agg_strict json_object_agg json_object_agg_strict json_object_agg_unique json_object_agg_unique_strict
	jsonb_agg jsonb_agg_strict jsonb_object_agg jsonb_object_agg_strict jsonb_object_agg_unique
	jsonb_object_agg_unique_strict max min mode percentile_cont percentile_disc range_agg range_intersect_agg
	regr_avgx regr_avgy regr_count regr_intercept regr_r2 regr_slope regr_sxx regr_sxy regr_syy stddev stddev_pop
	stddev_samp string_agg sum var_pop var_samp variance

	cume_dist dense_rank first_value lag last_value lead nth_value ntile percent_rank rank row_number

	array_append array_cat array_dims array_fill array_length array_lower array_ndims array_position array_positions
	array_prepend array_remove array_replace array_reverse array_sample array_shuffle array_sort array_to_string
	array_upper cardinality generate_series generate_subscripts trim_array unnest

	array_to_json json_array_elements json_array_elements_text json_array_length json_build_array json_build_object
	json_each json_each_text json_extract_path json_extract_path_text json_object json_object_keys
	json_populate_record json_populate_recordset json_strip_nulls json_to_record json_to_recordset json_typeof
	jsonb_array_elements jsonb_array_elements_text jsonb_array_length jsonb_build_array jsonb_build_object
	jsonb_concat jsonb_contained jsonb_contains jsonb_delete jsonb_delete_path jsonb_each jsonb_each_text
	jsonb_exists jsonb_exists_all jsonb_exists_any jsonb_extract_path jsonb_extract_path_text jsonb_insert
	jsonb_object jsonb_object_keys jsonb_path_exists jsonb_path_exists_tz jsonb_path_match jsonb_path_match_tz
	jsonb_path_query jsonb_path_query_array jsonb_path_query_array_tz jsonb_path_query_first
	jsonb_path_query_first_tz jsonb_path_query_tz jsonb_populate_record jsonb_populate_recordset jsonb_pretty
	jsonb_set jsonb_set_lax jsonb_strip_nulls jsonb_to_record jsonb_to_recordset jsonb_typeof row_to_json to_json
	to_jsonb

	datemultirange daterange int4multirange int4range int8multirange int8range isempty lower_inc lower_inf
	multirange nummultirange numrange range_merge tsmultirange tsrange tstzmultirange tstzrange upper_inc upper_inf

	array_to_tsvector json_to_tsvector jsonb_to_tsvector numnode phraseto_tsquery plainto_tsquery querytree setweight
	strip to_tsquery to_tsvector ts_delete ts_filter ts_headline ts_rank ts_rank_cd tsquery_phrase tsvector_to_array
	websearch_to_tsquery

	abbrev broadcast family host hostmask inet_merge inet_same_family masklen netmask network set_masklen

	area box center circle diagonal diameter height isclosed isopen line lseg npoints path point polygon radius slope
	width

	gen_random_uuid num_nonnulls num_nulls uuid_extract_timestamp uuid_extract_version uuidv4 uuidv7
	enum_first enum_last enum_range

	current_user_id current_user_email current_user_kind has_group link_token_hash
`)

func funcSet(names string) map[string]bool {
	set := map[string]bool{}
	for _, n := range strings.Fields(names) {
		set[n] = true
	}
	return set
}

var createFuncRe = regexp.MustCompile(`(?i)\bcreate\s+(?:or\s+replace\s+)?function\s+(?:(?:\{schema\}|"?\w+"?)\s*\.\s*)?"?(\w+)"?\s*\(`)

// allowOwnFuncs adds the functions the app's own hooks and migrations create to
// a set of allowed relations, keyed "name()" so that they cannot be mistaken for one.
func allowOwnFuncs(m *Manifest, allowed map[string]bool) {
	for _, t := range m.Tables {
		for _, stmts := range [][]string{t.Hooks, t.Migrate, t.PostMigrate} {
			for _, sql := range stmts {
				for _, f := range createFuncRe.FindAllStringSubmatch(sql, -1) {
					allowed[strings.ToLower(f[1])+"()"] = true
				}
			}
		}
	}
}

// anyFunc in a set of allowed relations accepts functions that are not listed.
const anyFunc = "*()"
