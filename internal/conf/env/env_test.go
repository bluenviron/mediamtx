package env_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/conf/env"
)

type myDuration time.Duration

func (d *myDuration) UnmarshalJSON(b []byte) error {
	var in string
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}

	du, err := time.ParseDuration(in)
	if err != nil {
		return err
	}
	*d = myDuration(du)

	return nil
}

// UnmarshalEnv implements env.Unmarshaler.
func (d *myDuration) UnmarshalEnv(_ string, v string) error {
	return d.UnmarshalJSON([]byte(`"` + v + `"`))
}

func TestLoadPrimitives(t *testing.T) {
	type subStruct2 struct {
		MyParam int64 `json:"myParam"`
	}

	type mapEntry struct {
		MyValue  string     `json:"myValue"`
		MyStruct subStruct2 `json:"myStruct"`
	}

	type testStruct struct {
		MyString           string               `json:"myString"`
		MyStringOpt        *string              `json:"myStringOpt"`
		MyInt              int64                `json:"myInt"`
		MyIntOpt           *int64               `json:"myIntOpt"`
		MyUint             uint64               `json:"myUint"`
		MyUintOpt          *uint64              `json:"myUintOpt"`
		MyFloat            float64              `json:"myFloat"`
		MyFloatOpt         *float64             `json:"myFloatOpt"`
		MyBool             bool                 `json:"myBool"`
		MyBoolOpt          *bool                `json:"myBoolOpt"`
		MyDuration         myDuration           `json:"myDuration"`
		MyDurationOpt      *myDuration          `json:"myDurationOpt"`
		MyDurationOptUnset *myDuration          `json:"myDurationOptUnset"`
		MyMap              map[string]*mapEntry `json:"myMap"`
		Unset              *bool                `json:"unset"`
	}

	var s testStruct

	t.Setenv("MYPREFIX_MYSTRING", "testcontent")
	t.Setenv("MYPREFIX_MYSTRINGOPT", "testcontent2")
	t.Setenv("MYPREFIX_MYINT", "123")
	t.Setenv("MYPREFIX_MYINTOPT", "456")
	t.Setenv("MYPREFIX_MYUINT", "8910")
	t.Setenv("MYPREFIX_MYUINTOPT", "112313")
	t.Setenv("MYPREFIX_MYFLOAT", "15.2")
	t.Setenv("MYPREFIX_MYFLOATOPT", "16.2")
	t.Setenv("MYPREFIX_MYBOOL", "yes")
	t.Setenv("MYPREFIX_MYBOOLOPT", "false")
	t.Setenv("MYPREFIX_MYDURATION", "22s")
	t.Setenv("MYPREFIX_MYDURATIONOPT", "30s")
	t.Setenv("MYPREFIX_MYMAP_MYKEY", "")
	t.Setenv("MYPREFIX_MYMAP_MYKEY2_MYVALUE", "asd")
	t.Setenv("MYPREFIX_MYMAP_MYKEY2_MYSTRUCT_MYPARAM", "456")

	err := env.Load("MYPREFIX", &s)
	require.NoError(t, err)

	require.Equal(t, testStruct{
		MyString:      "testcontent",
		MyStringOpt:   new("testcontent2"),
		MyInt:         123,
		MyIntOpt:      new(int64(456)),
		MyUint:        8910,
		MyUintOpt:     new(uint64(112313)),
		MyFloat:       15.2,
		MyFloatOpt:    new(16.2),
		MyBool:        true,
		MyBoolOpt:     new(false),
		MyDuration:    22000000000,
		MyDurationOpt: new(myDuration(30000000000)),
		MyMap: map[string]*mapEntry{
			"mykey": {
				MyValue: "",
				MyStruct: subStruct2{
					MyParam: 0,
				},
			},
			"mykey2": {
				MyValue: "asd",
				MyStruct: subStruct2{
					MyParam: 456,
				},
			},
		},
	}, s)
}

func TestLoadSlice(t *testing.T) {
	type testStruct struct {
		MySliceFloat          []float64 `json:"mySliceFloat"`
		MySliceString         []string  `json:"mySliceString"`
		MySliceStringEmpty    []string  `json:"mySliceStringEmpty"`
		MySliceStringOpt      *[]string `json:"mySliceStringOpt"`
		MySliceStringOptEmpty *[]string `json:"mySliceStringOptEmpty"`
		MySliceStringOptUnset *[]string `json:"mySliceStringOptUnset"`
	}

	var s testStruct

	t.Setenv("MYPREFIX_MYSLICEFLOAT", "0.5,0.5")
	t.Setenv("MYPREFIX_MYSLICESTRING", "val1,val2")
	t.Setenv("MYPREFIX_MYSLICESTRINGEMPTY", "")
	t.Setenv("MYPREFIX_MYSLICESTRINGOPT", "aa")
	t.Setenv("MYPREFIX_MYSLICESTRINGOPTEMPTY", "")

	err := env.Load("MYPREFIX", &s)
	require.NoError(t, err)

	require.Equal(t, testStruct{
		MySliceFloat: []float64{0.5, 0.5},
		MySliceString: []string{
			"val1",
			"val2",
		},
		MySliceStringEmpty:    []string{},
		MySliceStringOpt:      &[]string{"aa"},
		MySliceStringOptEmpty: &[]string{},
	}, s)
}

func TestLoadEmptyOptionalUintSlice(t *testing.T) {
	t.Setenv("MYPREFIX_LIST", "")

	var cfg struct {
		List *[]uint64 `json:"list"`
	}
	require.NoError(t, env.Load("MYPREFIX", &cfg))
	require.Equal(t, &[]uint64{}, cfg.List)
}

func TestLoadFixedWidthIntegers(t *testing.T) {
	t.Setenv("MYPREFIX_SIGNED", "-9223372036854775808")
	t.Setenv("MYPREFIX_UNSIGNED", "18446744073709551615")
	t.Setenv("MYPREFIX_UNSIGNEDLIST", "4294967296,18446744073709551615")

	var cfg struct {
		Signed       *int64   `json:"signed"`
		Unsigned     uint64   `json:"unsigned"`
		UnsignedList []uint64 `json:"unsignedList"`
	}
	require.NoError(t, env.Load("MYPREFIX", &cfg))
	require.Equal(t, new(int64(math.MinInt64)), cfg.Signed)
	require.Equal(t, uint64(math.MaxUint64), cfg.Unsigned)
	require.Equal(t, []uint64{4294967296, math.MaxUint64}, cfg.UnsignedList)
}

func TestLoadRejectsFixedWidthIntegerOverflow(t *testing.T) {
	for _, ca := range []struct {
		input  string
		dest   any
		prefix string
	}{
		{"9223372036854775808", new(int64), "MYPREFIX:"},
		{"-9223372036854775809", new(int64), "MYPREFIX:"},
		{"18446744073709551616", new(uint64), "MYPREFIX:"},
		{"1,18446744073709551616", new([]uint64), "MYPREFIX[1]:"},
	} {
		t.Run(ca.input, func(t *testing.T) {
			t.Setenv("MYPREFIX", ca.input)
			err := env.Load("MYPREFIX", ca.dest)
			require.ErrorContains(t, err, ca.prefix)
			require.ErrorContains(t, err, "value out of range")
		})
	}
}

func TestLoadRejectsNativeWidthIntegers(t *testing.T) {
	for name, dest := range map[string]any{"int": new(int), "uint": new(uint), "[]uint": new([]uint)} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("MYPREFIX", "1")
			require.EqualError(t, env.Load("MYPREFIX", dest), "unsupported type: "+name)
		})
	}
}

func TestLoadRejectsNonFiniteFloats(t *testing.T) {
	for _, value := range []string{"NaN", "+Inf", "-Inf"} {
		t.Run("scalar/"+value, func(t *testing.T) {
			t.Setenv("MYPREFIX", value)
			var v float64
			err := env.Load("MYPREFIX", &v)
			require.ErrorContains(t, err, "MYPREFIX: expected a finite number")
		})

		t.Run("slice/"+value, func(t *testing.T) {
			t.Setenv("MYPREFIX", "1,"+value)
			var v []float64
			err := env.Load("MYPREFIX", &v)
			require.ErrorContains(t, err, "MYPREFIX[1]: expected a finite number")
		})
	}
}

func TestLoadSliceStruct(t *testing.T) {
	type subStruct struct {
		URL      string `json:"url"`
		Username string `json:"username"`
		Password string `json:"password"`
		MyInt2   int64  `json:"myInt2"`
	}

	type testStruct struct {
		MySliceSubStruct         []subStruct  `json:"mySliceSubStruct"`
		MySliceSubStructOpt      *[]subStruct `json:"mySliceSubStructOpt"`
		MySliceSubStructOptUnset *[]subStruct `json:"mySliceSubStructOptUnset"`
	}

	var s testStruct

	t.Setenv("MYPREFIX_MYSLICESUBSTRUCT_0_URL", "url1")
	t.Setenv("MYPREFIX_MYSLICESUBSTRUCT_0_USERNAME", "user1")
	t.Setenv("MYPREFIX_MYSLICESUBSTRUCT_0_PASSWORD", "pass1")
	t.Setenv("MYPREFIX_MYSLICESUBSTRUCT_1_URL", "url2")
	t.Setenv("MYPREFIX_MYSLICESUBSTRUCT_1_PASSWORD", "pass2")
	t.Setenv("MYPREFIX_MYSLICESUBSTRUCTOPT_0_PASSWORD", "pwd")

	err := env.Load("MYPREFIX", &s)
	require.NoError(t, err)

	require.Equal(t, testStruct{
		MySliceSubStruct: []subStruct{
			{
				URL:      "url1",
				Username: "user1",
				Password: "pass1",
			},
			{
				URL:      "url2",
				Username: "",
				Password: "pass2",
			},
		},
		MySliceSubStructOpt: &[]subStruct{
			{
				Password: "pwd",
			},
		},
	}, s)
}

func TestLoadEmptySliceStruct(t *testing.T) {
	type subStruct struct {
		URL      string `json:"url"`
		Username string `json:"username"`
		Password string `json:"password"`
		MyInt2   int64  `json:"myInt2"`
	}

	type testStruct struct {
		MySliceSubStructEmpty []subStruct `json:"mySliceSubStructEmpty"`
	}

	var s testStruct

	t.Setenv("MYPREFIX_MYSLICESUBSTRUCTEMPTY", "")

	err := env.Load("MYPREFIX", &s)
	require.NoError(t, err)

	require.Equal(t, testStruct{
		MySliceSubStructEmpty: []subStruct{},
	}, s)
}

func TestLoadEmptyOptionalSlices(t *testing.T) {
	t.Setenv("MYPREFIX_FLOATS", "")
	t.Setenv("MYPREFIX_ITEMS", "")

	type item struct {
		Name string `json:"name"`
	}
	var cfg struct {
		Floats *[]float64 `json:"floats"`
		Items  *[]item    `json:"items"`
	}
	require.NoError(t, env.Load("MYPREFIX", &cfg))
	require.Equal(t, &[]float64{}, cfg.Floats)
	require.Equal(t, &[]item{}, cfg.Items)
}

func TestLoadPreloadedSliceStruct(t *testing.T) {
	type subStruct struct {
		URL      string `json:"url"`
		Username string `json:"username"`
		Password string `json:"password"`
		MyInt2   int64  `json:"myInt2"`
	}

	type testStruct struct {
		MySliceSubStructPreloaded  []subStruct `json:"mySliceSubStructPreloaded"`
		MySliceSubStructPreloaded2 []subStruct `json:"mySliceSubStructPreloaded2"`
	}

	s := testStruct{
		MySliceSubStructPreloaded: []subStruct{
			{
				URL:      "val1",
				Username: "val2",
			},
		},
		MySliceSubStructPreloaded2: []subStruct{
			{
				URL:      "val3",
				Username: "val4",
			},
		},
	}

	t.Setenv("MYPREFIX_MYSLICESUBSTRUCTPRELOADED_0_URL", "newurl")
	t.Setenv("MYPREFIX_MYSLICESUBSTRUCTPRELOADED2_1_URL", "newurl2")

	err := env.Load("MYPREFIX", &s)
	require.NoError(t, err)

	require.Equal(t, testStruct{
		MySliceSubStructPreloaded: []subStruct{
			{
				URL:      "newurl",
				Username: "val2",
			},
		},
		MySliceSubStructPreloaded2: []subStruct{
			{
				URL:      "val3",
				Username: "val4",
			},
			{
				URL: "newurl2",
			},
		},
	}, s)
}
