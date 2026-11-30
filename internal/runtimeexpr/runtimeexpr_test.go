package runtimeexpr

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseAcceptsTheGrammar(t *testing.T) {
	for _, expr := range []string{
		`$url`,
		`$method`,
		`$statusCode`,
		`$request.header.accept`,
		`$request.header.X-Trace_1`,
		`$response.header.Server`,
		`$request.query.queryUrl`,
		`$request.path.id`,
		`$request.query.`, // name = *char, so an empty name is the grammar's
		`$request.body`,
		`$request.body#`,
		`$request.body#/`,
		`$request.body#/user/uuid`,
		`$response.body#/successUrls/1`,
		`$request.body#/a~0b/c~1d`,
		`$request.body#/unterminated{`, // { and } are unescaped characters of a JSON Pointer token
		`$request.body#//`,             // an empty reference token
	} {
		_, err := Parse(expr)
		assert.NoError(t, err, expr)
	}
}

func TestParseRejectsWhatTheGrammarDoesNot(t *testing.T) {
	for expr, why := range map[string]string{
		``:                        "empty",
		`url`:                     "no dollar sign",
		`$urlx`:                   "$url takes no suffix",
		`$method.x`:               "$method takes no suffix",
		`$statusCode `:            "$statusCode takes no suffix",
		`$Request.path.id`:        "the keywords are case-sensitive",
		`$request`:                "no source",
		`$request.`:               "empty source",
		`$request.heder.X-Trace`:  "misspelled source",
		`$request.cookie.sid`:     "cookie is not a source",
		`$request.statusCode`:     "$statusCode is not a source",
		`$request.header.`:        "token is 1*tchar",
		`$request.header.X Trace`: "space is not a tchar",
		`$request.header.X:Trace`: "colon is not a tchar",
		`$request.header.X/Trace`: "slash is not a tchar",
		`$request.bodyx`:          "body takes only a # fragment",
		`$request.body/user`:      "the pointer needs the #",
		`$request.body#user`:      "a pointer is empty or starts with /",
		`$request.body#/a~`:       "~ must begin ~0 or ~1",
		`$request.body#/a~2`:      "~ must begin ~0 or ~1",
		`$request.body#/a~~0`:     "~ must begin ~0 or ~1",
	} {
		_, err := Parse(expr)
		assert.Error(t, err, "%q: %s", expr, why)
	}
}

func TestScanPassesConstants(t *testing.T) {
	for _, value := range []string{
		``,
		`constant`,
		`$5.00`,
		`$urlencoded`,
		`$requested`, // no dot, so it does not claim to be $request.
		`{"a":1}`,
		`{id}`,
		`https://example.org/hook`,
		`/pets/{petId}`,
		`a { b`,
		`$`,
	} {
		_, err := Scan(value)
		assert.NoError(t, err, value)
	}
}

func TestScanValidatesAnExpressionTheValueClaimsToBe(t *testing.T) {
	for _, value := range []string{
		`$url`,
		`$request.path.id`,
		`$response.body#/id`,
		`$request.body#/url`,
		`{$request.query.queryUrl}`,
		`http://notificationServer.com?transactionId={$request.body#/id}&email={$request.body#/email}`,
		`{$url}`,
		`{$method}{$statusCode}`,
		`{$request.body#/unterminated{}`,
	} {
		_, err := Scan(value)
		assert.NoError(t, err, value)
	}

	for value, why := range map[string]string{
		`$request.heder.X-Trace`:                "misspelled source, bare",
		`$response.query`:                       "no name",
		`$request.body#/a~`:                     "bad pointer, bare",
		`$request.header.X Y`:                   "bad token, bare",
		`{$request.body#/url`:                   "the issue's unterminated key",
		`http://x/{$request.body#/id`:           "unterminated inside text",
		`http://x/{$request.heder.a}`:           "bad expression inside braces",
		`{$foo}`:                                "braces open with $ but it is no expression",
		`{$request.body#/a}{$request.body#/b~}`: "second segment is bad",
		`{$request.body#/a}/{$request.body#/b`:  "second segment is unterminated",
		`{$request.header.}`:                    "empty token inside braces",
	} {
		_, err := Scan(value)
		assert.Error(t, err, "%q: %s", value, why)
	}
}

func TestScanNamesTheProblem(t *testing.T) {
	_, err := Scan(`$request.heder.X`)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "header")

	_, err = Scan(`{$request.body#/url`)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "closing")
}

func TestParseExplainsWhichRuleFailed(t *testing.T) {
	for expr, want := range map[string]string{
		`$request.bodyx`: "body may only be followed by #",
		`$urlx`:          "not a runtime expression: expected",
		`url`:            "does not begin with $",
		`$request.what`:  "unknown source",
	} {
		_, err := Parse(expr)
		require.Error(t, err, expr)
		assert.Contains(t, err.Error(), want, expr)
	}
}

func TestParseReportsWhatTheExpressionNames(t *testing.T) {
	for expr, want := range map[string]Expression{
		`$url`:                     {},
		`$method`:                  {},
		`$statusCode`:              {},
		`$request.path.id`:         {Request: true, Source: SourcePath, Name: "id"},
		`$request.query.q`:         {Request: true, Source: SourceQuery, Name: "q"},
		`$request.header.X-Trace`:  {Request: true, Source: SourceHeader, Name: "X-Trace"},
		`$response.header.Server`:  {Source: SourceHeader, Name: "Server"},
		`$response.query.x`:        {Source: SourceQuery, Name: "x"},
		`$request.body#/user/uuid`: {Request: true, Source: SourceBody},
		`$response.body`:           {Source: SourceBody},
	} {
		got, err := Parse(expr)
		require.NoError(t, err, expr)
		assert.Equal(t, want, got, expr)
	}
}

func TestScanReturnsEveryExpressionTheValueHolds(t *testing.T) {
	got, err := Scan(`http://x/{$request.path.id}/{$url}?q={$request.query.q}`)
	require.NoError(t, err)
	assert.Equal(t, []Expression{
		{Request: true, Source: SourcePath, Name: "id"},
		{},
		{Request: true, Source: SourceQuery, Name: "q"},
	}, got)

	got, err = Scan(`$request.header.Accept`)
	require.NoError(t, err)
	assert.Equal(t, []Expression{{Request: true, Source: SourceHeader, Name: "Accept"}}, got)

	got, err = Scan(`constant`)
	require.NoError(t, err)
	assert.Empty(t, got)
}
